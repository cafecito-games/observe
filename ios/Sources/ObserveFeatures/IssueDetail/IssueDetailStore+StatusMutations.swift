// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueDetailStore {
    /// Applies `action` optimistically through the shared ``IssueStatusMutator``.
    @discardableResult
    public func performStatusAction(_ action: IssueStatusAction) async -> Result<IssueGroup, ObserveError> {
        await updateStatus(to: action.targetStatus)
    }

    /// Marks the loaded issue as resolved optimistically with rollback on failure.
    @discardableResult
    public func resolve() async -> Result<IssueGroup, ObserveError> {
        await updateStatus(to: .resolved)
    }

    /// Marks the loaded issue as ignored optimistically with rollback on failure.
    @discardableResult
    public func ignore() async -> Result<IssueGroup, ObserveError> {
        await updateStatus(to: .ignored)
    }

    /// Reopens the loaded issue back to unresolved optimistically with rollback on failure.
    @discardableResult
    public func reopen() async -> Result<IssueGroup, ObserveError> {
        await updateStatus(to: .unresolved)
    }

    /// Optimistically transitions the loaded issue to `newStatus` via ``IssueStatusMutator`` and
    /// rolls back to its exact server-confirmed status with a rollback error message if the request fails.
    @discardableResult
    public func updateStatus(to newStatus: IssueStatus) async -> Result<IssueGroup, ObserveError> {
        guard case .loaded(let currentDetail) = state else {
            return .failure(.notFound(message: "Issue details are not loaded."))
        }

        let originalIssue = currentDetail.issue
        guard originalIssue.status != newStatus else {
            return .success(originalIssue)
        }

        let token = UUID()
        invalidateInFlightLoadsForMutation()
        stageOptimisticMutation(targetStatus: newStatus)

        let outcome = await runSerializedStatusMutation(
            fallbackIssue: originalIssue,
            targetStatus: newStatus,
            token: token
        )
        guard latestMutationToken == token else {
            return outcome.result
        }

        clearInFlightMutationState(token: token)
        return finalizeStatusMutation(
            result: outcome.result,
            baselineIssue: outcome.baselineIssue,
            targetStatus: newStatus,
            token: token
        )
    }

    /// Reverts the most recent server-confirmed status mutation back to its previous status.
    ///
    /// Returns `nil` when no confirmed undoable mutation exists or while another mutation is in flight.
    @discardableResult
    public func undoLastStatusChange() async -> Result<IssueGroup, ObserveError>? {
        guard !isMutatingStatus, let record = activeUndoRecord else {
            return nil
        }

        let undoToken = UUID()
        invalidateInFlightLoadsForMutation()
        undoBanner = nil
        activeUndoRecord = nil
        mutationErrorBanner = nil
        pendingMutationTargetStatus = record.previousStatus
        isMutatingStatus = true
        applyIssueStatusToLoadedState(record.previousStatus)

        let outcome = await runSerializedStatusMutation(
            fallbackIssue: record.originalIssue,
            targetStatus: record.previousStatus,
            token: undoToken
        )
        guard latestMutationToken == undoToken else {
            return outcome.result
        }

        clearInFlightMutationState(token: undoToken)
        switch outcome.result {
        case .success(let restoredIssue):
            replaceLoadedIssue(restoredIssue)
            return .success(restoredIssue)
        case .failure(let observeError):
            let confirmedRollback =
                lastConfirmedIssue ?? Self.issueWithStatus(record.originalIssue, status: record.appliedStatus)
            replaceLoadedIssue(confirmedRollback)
            mutationErrorBanner = IssueMutationErrorBanner(
                groupID: record.originalIssue.groupID,
                issueTitle: record.originalIssue.title,
                action: IssueStatusAction.forTargetStatus(record.appliedStatus),
                error: observeError,
                serverURL: serverURL,
                isUndoFailure: true
            )
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
            return .failure(observeError)
        }
    }

    /// Dismisses the active undo confirmation banner without reverting the mutation.
    public func dismissUndoBanner() {
        undoBanner = nil
        activeUndoRecord = nil
    }

    /// Dismisses the active rollback error banner.
    public func dismissMutationErrorBanner() {
        mutationErrorBanner = nil
    }

    internal static func issueWithStatus(_ issue: IssueGroup, status: IssueStatus) -> IssueGroup {
        IssueGroup(
            groupID: issue.groupID,
            projectID: issue.projectID,
            status: status,
            level: issue.level,
            title: issue.title,
            culprit: issue.culprit,
            service: issue.service,
            firstSeen: issue.firstSeen,
            lastSeen: issue.lastSeen,
            eventCount: issue.eventCount,
            lastEventID: issue.lastEventID,
            lastRelease: issue.lastRelease,
            lastEnvironment: issue.lastEnvironment,
            gitHubIssues: issue.gitHubIssues
        )
    }

    private func stageOptimisticMutation(targetStatus: IssueStatus) {
        pendingMutationTargetStatus = targetStatus
        isMutatingStatus = true
        undoBanner = nil
        activeUndoRecord = nil
        mutationErrorBanner = nil
        applyIssueStatusToLoadedState(targetStatus)
    }

    private func runSerializedStatusMutation(
        fallbackIssue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) async -> SerializedMutationOutcome {
        let previousTask = activeMutationTask
        latestMutationToken = token
        let mutator = statusMutator

        let task = Task<SerializedMutationOutcome, Never> { [weak self] in
            if let previousTask {
                _ = await previousTask.value
            }
            let baselineIssue = self?.lastConfirmedIssue ?? fallbackIssue
            let result = await mutator.updateStatus(of: baselineIssue, to: targetStatus)
            if case .success(let updatedIssue) = result {
                self?.lastConfirmedIssue = updatedIssue
                self?.invalidateInFlightLoadsForMutation()
            }
            return SerializedMutationOutcome(result: result, baselineIssue: baselineIssue)
        }

        activeMutationTask = task
        let outcome = await task.value
        if latestMutationToken == token {
            activeMutationTask = nil
        }
        return outcome
    }

    private func finalizeStatusMutation(
        result: Result<IssueGroup, ObserveError>,
        baselineIssue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) -> Result<IssueGroup, ObserveError> {
        switch result {
        case .success(let updatedIssue):
            replaceLoadedIssue(updatedIssue)
            activeUndoRecord = DetailUndoRecord(
                id: token,
                originalIssue: baselineIssue,
                previousStatus: baselineIssue.status,
                appliedStatus: updatedIssue.status
            )
            undoBanner = IssueUndoBanner(
                id: token,
                issue: baselineIssue,
                previousStatus: baselineIssue.status,
                appliedStatus: updatedIssue.status
            )
            return .success(updatedIssue)
        case .failure(let observeError):
            undoBanner = nil
            activeUndoRecord = nil
            replaceLoadedIssue(lastConfirmedIssue ?? baselineIssue)
            mutationErrorBanner = IssueMutationErrorBanner(
                groupID: baselineIssue.groupID,
                issueTitle: baselineIssue.title,
                action: IssueStatusAction.forTargetStatus(targetStatus),
                error: observeError,
                serverURL: serverURL
            )
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
            return .failure(observeError)
        }
    }

    private func clearInFlightMutationState(token: UUID) {
        if latestMutationToken == token {
            pendingMutationTargetStatus = nil
            isMutatingStatus = false
        }
    }

    private func applyIssueStatusToLoadedState(_ status: IssueStatus) {
        guard case .loaded(let currentDetail) = state else {
            return
        }
        let updatedIssue = Self.issueWithStatus(currentDetail.issue, status: status)
        state = .loaded(IssueDetail(issue: updatedIssue, events: currentDetail.events))
    }

    private func replaceLoadedIssue(_ updatedIssue: IssueGroup) {
        guard case .loaded(let currentDetail) = state else {
            return
        }
        state = .loaded(IssueDetail(issue: updatedIssue, events: currentDetail.events))
    }
}
