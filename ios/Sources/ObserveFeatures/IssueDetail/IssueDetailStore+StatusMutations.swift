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
    /// rolls back to its exact prior status with a rollback error message if the request fails.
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
        stageOptimisticMutation(
            originalIssue: originalIssue,
            targetStatus: newStatus,
            token: token
        )

        let result = await runSerializedStatusMutation(
            issue: originalIssue,
            targetStatus: newStatus,
            token: token
        )
        guard latestMutationToken == token else {
            return result
        }

        clearInFlightMutationState(token: token)
        return finalizeStatusMutation(
            result: result,
            originalIssue: originalIssue,
            targetStatus: newStatus,
            token: token
        )
    }

    /// Reverts the most recent optimistic status mutation back to its previous status.
    @discardableResult
    public func undoLastStatusChange() async -> Result<IssueGroup, ObserveError>? {
        guard let record = activeUndoRecord else {
            return nil
        }

        let undoToken = UUID()
        undoBanner = nil
        activeUndoRecord = nil
        mutationErrorBanner = nil
        pendingMutationTargetStatus = record.previousStatus
        isMutatingStatus = true
        applyIssueStatusToLoadedState(record.previousStatus)

        let result = await runSerializedStatusMutation(
            issue: record.originalIssue,
            targetStatus: record.previousStatus,
            token: undoToken
        )
        guard latestMutationToken == undoToken else {
            return result
        }

        clearInFlightMutationState(token: undoToken)
        switch result {
        case .success(let restoredIssue):
            replaceLoadedIssue(restoredIssue)
            return .success(restoredIssue)
        case .failure(let observeError):
            applyIssueStatusToLoadedState(record.appliedStatus)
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
            lastEnvironment: issue.lastEnvironment
        )
    }

    private func stageOptimisticMutation(
        originalIssue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) {
        pendingMutationTargetStatus = targetStatus
        isMutatingStatus = true
        applyIssueStatusToLoadedState(targetStatus)

        activeUndoRecord = DetailUndoRecord(
            id: token,
            originalIssue: originalIssue,
            previousStatus: originalIssue.status,
            appliedStatus: targetStatus
        )
        undoBanner = IssueUndoBanner(
            id: token,
            issue: originalIssue,
            previousStatus: originalIssue.status,
            appliedStatus: targetStatus
        )
        mutationErrorBanner = nil
    }

    private func runSerializedStatusMutation(
        issue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) async -> Result<IssueGroup, ObserveError> {
        let previousTask = activeMutationTask
        latestMutationToken = token
        let mutator = statusMutator

        let task = Task<Result<IssueGroup, ObserveError>, Never> {
            if let previousTask {
                _ = await previousTask.value
            }
            return await mutator.updateStatus(of: issue, to: targetStatus)
        }

        activeMutationTask = task
        let result = await task.value
        if latestMutationToken == token {
            activeMutationTask = nil
        }
        return result
    }

    private func finalizeStatusMutation(
        result: Result<IssueGroup, ObserveError>,
        originalIssue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) -> Result<IssueGroup, ObserveError> {
        switch result {
        case .success(let updatedIssue):
            replaceLoadedIssue(updatedIssue)
            return .success(updatedIssue)
        case .failure(let observeError):
            if undoBanner?.id == token {
                undoBanner = nil
                activeUndoRecord = nil
            }
            replaceLoadedIssue(originalIssue)
            mutationErrorBanner = IssueMutationErrorBanner(
                groupID: originalIssue.groupID,
                issueTitle: originalIssue.title,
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
