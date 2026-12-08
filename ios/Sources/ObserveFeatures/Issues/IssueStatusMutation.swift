// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Semantic status transition actions available for an issue group across list and detail screens.
public enum IssueStatusAction: String, Sendable, Hashable, CaseIterable {
    case resolve
    case ignore
    case reopen

    /// Target ``IssueStatus`` transmitted to `PATCH /v1/issues/{group_id}`.
    public var targetStatus: IssueStatus {
        switch self {
        case .resolve:
            return .resolved
        case .ignore:
            return .ignored
        case .reopen:
            return .unresolved
        }
    }

    /// Short imperative button title for swipe and toolbar actions.
    public var buttonTitle: String {
        switch self {
        case .resolve:
            return "Resolve"
        case .ignore:
            return "Ignore"
        case .reopen:
            return "Reopen"
        }
    }

    /// SF Symbol icon matching the action.
    public var systemImage: String {
        switch self {
        case .resolve:
            return "checkmark"
        case .ignore:
            return "eye.slash"
        case .reopen:
            return "arrow.uturn.backward"
        }
    }

    /// Past-tense confirmation headline used in undo banners.
    public var pastTenseHeadline: String {
        switch self {
        case .resolve:
            return "Issue resolved"
        case .ignore:
            return "Issue ignored"
        case .reopen:
            return "Issue reopened"
        }
    }

    /// Infinitive verb used in rollback error copy.
    public var failureVerb: String {
        switch self {
        case .resolve:
            return "resolve"
        case .ignore:
            return "ignore"
        case .reopen:
            return "reopen"
        }
    }

    /// Semantic status action corresponding to transitioning into `targetStatus`.
    public static func forTargetStatus(_ status: IssueStatus) -> IssueStatusAction {
        switch status {
        case .resolved:
            return .resolve
        case .ignored:
            return .ignore
        case .unresolved:
            return .reopen
        }
    }

    /// Actions applicable when an issue currently holds `status`.
    public static func availableActions(for status: IssueStatus) -> [IssueStatusAction] {
        switch status {
        case .unresolved:
            return [.resolve, .ignore]
        case .resolved:
            return [.reopen, .ignore]
        case .ignored:
            return [.reopen, .resolve]
        }
    }
}

/// Shared status-mutation contract so both the Issues list (#99) and Issue detail (#100)
/// execute `PATCH /v1/issues/{group_id}` with identical status semantics and error classification.
@MainActor
public protocol IssueStatusMutator: AnyObject {
    /// Transitions `issue` to `newStatus` via `PATCH /v1/issues/{group_id}`.
    @discardableResult
    func updateStatus(
        of issue: IssueGroup,
        to newStatus: IssueStatus
    ) async -> Result<IssueGroup, ObserveError>
}

extension IssueStatusMutator {
    /// Marks `issue` as resolved.
    @discardableResult
    public func resolve(_ issue: IssueGroup) async -> Result<IssueGroup, ObserveError> {
        await updateStatus(of: issue, to: .resolved)
    }

    /// Marks `issue` as ignored.
    @discardableResult
    public func ignore(_ issue: IssueGroup) async -> Result<IssueGroup, ObserveError> {
        await updateStatus(of: issue, to: .ignored)
    }

    /// Reopens `issue` back to unresolved.
    @discardableResult
    public func reopen(_ issue: IssueGroup) async -> Result<IssueGroup, ObserveError> {
        await updateStatus(of: issue, to: .unresolved)
    }
}

/// Reusable direct ``IssueStatusMutator`` backed by ``IssueService`` for screens that mutate
/// issue status outside the list store (such as Issue detail).
@MainActor
public final class ServiceIssueStatusMutator: IssueStatusMutator {
    private let issueService: any IssueService

    public init(issueService: any IssueService) {
        self.issueService = issueService
    }

    @discardableResult
    public func updateStatus(
        of issue: IssueGroup,
        to newStatus: IssueStatus
    ) async -> Result<IssueGroup, ObserveError> {
        do {
            let updated = try await issueService.updateIssueStatus(
                groupID: issue.groupID,
                status: newStatus
            )
            return .success(updated)
        } catch {
            return .failure(Self.classifyError(error))
        }
    }

    internal static func classifyError(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if error is CancellationError {
            return .cancelled
        }
        return .transport(message: error.localizedDescription)
    }
}

/// Undo banner model presented immediately after an optimistic status transition.
public struct IssueUndoBanner: Sendable, Hashable, Identifiable {
    public let id: UUID
    public let issue: IssueGroup
    public let previousStatus: IssueStatus
    public let appliedStatus: IssueStatus
    public let action: IssueStatusAction

    public init(
        id: UUID = UUID(),
        issue: IssueGroup,
        previousStatus: IssueStatus,
        appliedStatus: IssueStatus
    ) {
        self.id = id
        self.issue = issue
        self.previousStatus = previousStatus
        self.appliedStatus = appliedStatus
        self.action = IssueStatusAction.forTargetStatus(appliedStatus)
    }

    public var title: String {
        action.pastTenseHeadline
    }

    public var subtitle: String {
        issue.title
    }
}

/// User-facing rollback banner presented when an optimistic status mutation fails on the server.
public struct IssueMutationErrorBanner: Sendable, Hashable, Identifiable {
    public let id: UUID
    public let groupID: String
    public let issueTitle: String
    public let action: IssueStatusAction
    public let error: ObserveError
    public let title: String
    public let message: String

    public init(
        id: UUID = UUID(),
        groupID: String,
        issueTitle: String,
        action: IssueStatusAction,
        error: ObserveError,
        serverURL: URL? = nil,
        isUndoFailure: Bool = false
    ) {
        let guidance = error.presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
        self.id = id
        self.groupID = groupID
        self.issueTitle = issueTitle
        self.action = action
        self.error = error
        if isUndoFailure {
            self.title = "Could not undo status change"
            self.message = "\"\(issueTitle)\" kept its updated status. \(guidance.message)"
        } else {
            self.title = "Could not \(action.failureVerb) issue"
            self.message = "Restored \"\(issueTitle)\" to its previous position. \(guidance.message)"
        }
    }
}

/// Per-row loading state for an issue group's 24-hour event-rate sparkline.
public enum IssueSparklineState: Sendable, Equatable {
    case loading
    case loaded(IssueSparklineSeries)
    case failed
}

/// 24-hour bucketed event-rate series rendered inside an issue list row sparkline.
public struct IssueSparklineSeries: Sendable, Equatable {
    public let points: [ObserveChartPoint]
    public let timeRange: ClosedRange<Date>
    public let totalEventsIn24Hours: Int

    public init(
        points: [ObserveChartPoint],
        timeRange: ClosedRange<Date>,
        totalEventsIn24Hours: Int
    ) {
        self.points = points
        self.timeRange = timeRange
        self.totalEventsIn24Hours = totalEventsIn24Hours
    }
}
