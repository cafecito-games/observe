// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueStore {
    /// Applies a status change optimistically, exposes an undo banner, and rolls the row back to
    /// its exact prior position with a user-facing error message if `PATCH /v1/issues/{group_id}` fails.
    @discardableResult
    public func updateStatus(
        of issue: IssueGroup,
        to newStatus: IssueStatus
    ) async -> Result<IssueGroup, ObserveError> {
        guard issue.status != newStatus else {
            return .success(issue)
        }

        let token = UUID()
        let anchor = captureRowAnchor(for: issue.groupID)
        stageOptimisticMutation(issue: issue, targetStatus: newStatus, token: token, anchor: anchor)

        let result = await runSerializedStatusPatch(
            groupID: issue.groupID,
            issue: issue,
            targetStatus: newStatus,
            token: token
        )
        guard latestMutationToken[issue.groupID] == token else {
            return result
        }

        clearInFlightMutation(for: issue.groupID, token: token)
        return finalizeStatusMutation(
            result: result,
            originalIssue: issue,
            targetStatus: newStatus,
            token: token,
            anchor: anchor
        )
    }

    /// Reverts the most recent optimistic status mutation back to its previous status and exact row position.
    @discardableResult
    public func undoLastStatusChange() async -> Result<IssueGroup, ObserveError>? {
        guard let record = activeUndoRecord else {
            return nil
        }

        let undoToken = UUID()
        stageOptimisticUndo(record: record, token: undoToken)

        let groupID = record.originalIssue.groupID
        let result = await runSerializedStatusPatch(
            groupID: groupID,
            issue: record.originalIssue,
            targetStatus: record.previousStatus,
            token: undoToken
        )
        guard latestMutationToken[groupID] == undoToken else {
            return result
        }

        clearInFlightMutation(for: groupID, token: undoToken)
        return finalizeUndoMutation(result: result, record: record)
    }

    /// Dismisses the active undo banner without reverting the mutation.
    public func dismissUndoBanner() {
        undoBanner = nil
        activeUndoRecord = nil
    }

    /// Dismisses the active rollback error banner.
    public func dismissMutationErrorBanner() {
        mutationErrorBanner = nil
    }

    internal func applyInFlightMutations(to issues: [IssueGroup]) -> [IssueGroup] {
        guard !inFlightMutations.isEmpty else {
            return issues
        }
        return issues.compactMap { issue in
            guard let pending = inFlightMutations[issue.groupID] else {
                return issue
            }
            if pending.targetStatus != query.status {
                return nil
            }
            return Self.issueWithStatus(issue, status: pending.targetStatus)
        }
    }

    private func stageOptimisticMutation(
        issue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID,
        anchor: RowAnchor
    ) {
        inFlightMutations[issue.groupID] = PendingStatusMutation(
            token: token,
            targetStatus: targetStatus
        )
        inFlightMutationGroupIDs.insert(issue.groupID)

        if query.status != targetStatus {
            removeIssue(groupID: issue.groupID)
        } else {
            replaceOrKeepIssue(Self.issueWithStatus(issue, status: targetStatus))
        }

        activeUndoRecord = UndoStatusRecord(
            id: token,
            originalIssue: issue,
            anchor: anchor,
            previousStatus: issue.status,
            appliedStatus: targetStatus
        )
        undoBanner = IssueUndoBanner(
            id: token,
            issue: issue,
            previousStatus: issue.status,
            appliedStatus: targetStatus
        )
        if mutationErrorBanner?.groupID == issue.groupID {
            mutationErrorBanner = nil
        }
    }

    private func stageOptimisticUndo(record: UndoStatusRecord, token: UUID) {
        let groupID = record.originalIssue.groupID
        undoBanner = nil
        activeUndoRecord = nil
        if mutationErrorBanner?.groupID == groupID {
            mutationErrorBanner = nil
        }

        inFlightMutations[groupID] = PendingStatusMutation(
            token: token,
            targetStatus: record.previousStatus
        )
        inFlightMutationGroupIDs.insert(groupID)

        if query.status == record.previousStatus {
            restoreIssue(record.originalIssue, anchor: record.anchor)
        } else if query.status == record.appliedStatus {
            removeIssue(groupID: groupID)
        }
    }

    private func finalizeStatusMutation(
        result: Result<IssueGroup, ObserveError>,
        originalIssue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID,
        anchor: RowAnchor
    ) -> Result<IssueGroup, ObserveError> {
        switch result {
        case .success(let updatedIssue):
            reconcileSucceededMutation(updatedIssue)
            return .success(updatedIssue)
        case .failure(let observeError):
            if undoBanner?.id == token {
                undoBanner = nil
                activeUndoRecord = nil
            }
            rollbackFailedMutation(
                originalIssue: originalIssue,
                failedTargetStatus: targetStatus,
                anchor: anchor
            )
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

    private func finalizeUndoMutation(
        result: Result<IssueGroup, ObserveError>,
        record: UndoStatusRecord
    ) -> Result<IssueGroup, ObserveError> {
        switch result {
        case .success(let restoredIssue):
            reconcileSucceededMutation(restoredIssue)
            return .success(restoredIssue)
        case .failure(let observeError):
            let groupID = record.originalIssue.groupID
            if query.status == record.previousStatus {
                removeIssue(groupID: groupID)
            } else if query.status == record.appliedStatus {
                let reapplied = Self.issueWithStatus(record.originalIssue, status: record.appliedStatus)
                restoreIssue(reapplied, anchor: record.anchor)
            }
            mutationErrorBanner = IssueMutationErrorBanner(
                groupID: groupID,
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

    private func captureRowAnchor(for groupID: String) -> RowAnchor {
        guard
            case .loaded(let loadedIssues) = state,
            let index = loadedIssues.firstIndex(where: { $0.groupID == groupID })
        else {
            return RowAnchor(originalIndex: 0, predecessorGroupID: nil, successorGroupID: nil)
        }
        let predecessor = index > 0 ? loadedIssues[index - 1].groupID : nil
        let successor = (index + 1 < loadedIssues.count) ? loadedIssues[index + 1].groupID : nil
        return RowAnchor(
            originalIndex: index,
            predecessorGroupID: predecessor,
            successorGroupID: successor
        )
    }

    private func runSerializedStatusPatch(
        groupID: String,
        issue: IssueGroup,
        targetStatus: IssueStatus,
        token: UUID
    ) async -> Result<IssueGroup, ObserveError> {
        let previousTask = mutationTasks[groupID]
        latestMutationToken[groupID] = token
        let service = issueService

        let task = Task<Result<IssueGroup, ObserveError>, Never> {
            if let previousTask {
                _ = await previousTask.value
            }
            let mutator = ServiceIssueStatusMutator(issueService: service)
            return await mutator.updateStatus(of: issue, to: targetStatus)
        }

        mutationTasks[groupID] = task
        let result = await task.value
        if latestMutationToken[groupID] == token {
            mutationTasks.removeValue(forKey: groupID)
        }
        return result
    }

    private func clearInFlightMutation(for groupID: String, token: UUID) {
        if inFlightMutations[groupID]?.token == token {
            inFlightMutations.removeValue(forKey: groupID)
            inFlightMutationGroupIDs.remove(groupID)
        }
    }

    private func reconcileSucceededMutation(_ updatedIssue: IssueGroup) {
        guard case .loaded = state else {
            return
        }
        if query.status == updatedIssue.status {
            replaceOrKeepIssue(updatedIssue)
        } else {
            removeIssue(groupID: updatedIssue.groupID)
        }
    }

    private func rollbackFailedMutation(
        originalIssue: IssueGroup,
        failedTargetStatus: IssueStatus,
        anchor: RowAnchor
    ) {
        if query.status == originalIssue.status {
            restoreIssue(originalIssue, anchor: anchor)
        } else if query.status == failedTargetStatus {
            removeIssue(groupID: originalIssue.groupID)
        }
    }

    private func removeIssue(groupID: String) {
        guard case .loaded(var currentIssues) = state else {
            return
        }
        currentIssues.removeAll { $0.groupID == groupID }
        state = .loaded(currentIssues)
    }

    private func replaceOrKeepIssue(_ issue: IssueGroup) {
        guard case .loaded(var currentIssues) = state else {
            return
        }
        if let existingIndex = currentIssues.firstIndex(where: { $0.groupID == issue.groupID }) {
            currentIssues[existingIndex] = issue
            state = .loaded(currentIssues)
        }
    }

    private func restoreIssue(_ issue: IssueGroup, anchor: RowAnchor) {
        guard case .loaded(var currentIssues) = state else {
            return
        }
        if let existingIndex = currentIssues.firstIndex(where: { $0.groupID == issue.groupID }) {
            currentIssues[existingIndex] = issue
            state = .loaded(currentIssues)
            return
        }

        let insertionIndex = Self.resolvedInsertionIndex(
            for: issue.groupID,
            in: currentIssues,
            anchor: anchor,
            baselineOrder: baselineGroupOrder
        )
        currentIssues.insert(issue, at: insertionIndex)
        state = .loaded(currentIssues)
    }

    private static func resolvedInsertionIndex(
        for groupID: String,
        in issues: [IssueGroup],
        anchor: RowAnchor,
        baselineOrder: [String: Int]
    ) -> Int {
        if let targetOrder = baselineOrder[groupID] {
            if let nextIndex = issues.firstIndex(where: { existing in
                guard let existingOrder = baselineOrder[existing.groupID] else {
                    return false
                }
                return existingOrder > targetOrder
            }) {
                return nextIndex
            }
            return issues.endIndex
        }
        if let successorID = anchor.successorGroupID {
            if let successorIndex = issues.firstIndex(where: { $0.groupID == successorID }) {
                return successorIndex
            }
        }
        if let predecessorID = anchor.predecessorGroupID {
            if let predecessorIndex = issues.firstIndex(where: { $0.groupID == predecessorID }) {
                return predecessorIndex + 1
            }
        }
        return min(anchor.originalIndex, issues.count)
    }

    private static func issueWithStatus(_ issue: IssueGroup, status: IssueStatus) -> IssueGroup {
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
}
