// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Result returned when creating a new board or duplicating an existing board succeeds atomically.
public struct DashboardLifecycleCreateResult: Sendable {
    public let catalogID: DashboardCatalogID
    public let record: LocalDashboardRecord
    public let session: DashboardEditSession

    public init(
        catalogID: DashboardCatalogID,
        record: LocalDashboardRecord,
        session: DashboardEditSession
    ) {
        self.catalogID = catalogID
        self.record = record
        self.session = session
    }
}

/// Source-explicit confirmation payload prepared before deleting a `.local` or `.published` board.
public struct DashboardDeleteConfirmationState: Sendable, Hashable, Identifiable {
    public var id: DashboardCatalogID {
        catalogID
    }

    public let catalogID: DashboardCatalogID
    public let dashboardName: String
    public let title: String
    public let seenRevision: Int64?
    public let confirmedRevision: Int64?
    public let updatedBy: String?
    public let updatedAt: Date?
    public let revisionChangedSinceSeen: Bool
    public let hasSameNameOtherSource: Bool

    public var source: DashboardSource {
        catalogID.source
    }

    public init(
        catalogID: DashboardCatalogID,
        dashboardName: String,
        title: String,
        seenRevision: Int64? = nil,
        confirmedRevision: Int64? = nil,
        updatedBy: String? = nil,
        updatedAt: Date? = nil,
        revisionChangedSinceSeen: Bool = false,
        hasSameNameOtherSource: Bool = false
    ) {
        self.catalogID = catalogID
        self.dashboardName = dashboardName
        self.title = title
        self.seenRevision = seenRevision
        self.confirmedRevision = confirmedRevision
        self.updatedBy = updatedBy
        self.updatedAt = updatedAt
        self.revisionChangedSinceSeen = revisionChangedSinceSeen
        self.hasSameNameOtherSource = hasSameNameOtherSource
    }
}

/// Lifecycle state for a published delete operation, including pre-confirm list refresh,
/// revision-change reconfirmation, and ambiguous-outcome reconciliation.
public enum DashboardPublishedDeletePhase: Sendable, Hashable {
    case idle
    case checkingCurrentRevision(DashboardCatalogID)
    case awaitingConfirmation(DashboardDeleteConfirmationState)
    case deleting(DashboardDeleteConfirmationState)
    case reconciling(DashboardDeleteConfirmationState)
    case alreadyDeleted(dashboardName: String)
    case stillExistsAfterAmbiguousDelete(DashboardDeleteConfirmationState, message: String)
    case indeterminate(DashboardDeleteConfirmationState, message: String)
    case failed(DashboardDeleteConfirmationState?, message: String, requiresReenrollment: Bool)
}

/// Deferred lifecycle request queued when the user triggers a board lifecycle action while
/// another edit session has unsaved changes.
public enum DashboardPendingLifecycleAction: Sendable, Hashable {
    case createNewBoard
    case duplicateBoard(DashboardCatalogID)
    case deleteBoard(DashboardCatalogID)
    case resetOnCallOverride
}

/// Typed errors thrown by ``DashboardLifecycleController``.
public enum DashboardLifecycleError: Error, Sendable, Hashable, LocalizedError {
    case activeDirtyEditSession
    case invalidInput(String)
    case publishedCollisionNotAcknowledged(name: String)
    case sourceNotReadable(name: String, reason: String)
    case builtInCannotBeDeleted
    case builtInCannotBePublished
    case builtInHasNoOverrideToReset
    case persistenceFailed(String)

    public var errorDescription: String? {
        switch self {
        case .activeDirtyEditSession:
            return "Finish or discard your unsaved dashboard changes before managing boards."
        case .invalidInput(let message):
            return message
        case .publishedCollisionNotAcknowledged(let name):
            return "Acknowledge the existing published dashboard '\(name)' before creating."
        case .sourceNotReadable(let name, let reason):
            return "Cannot duplicate '\(name)' losslessly: \(reason)"
        case .builtInCannotBeDeleted:
            return "Built-in On call cannot be deleted. Reset its local override instead."
        case .builtInCannotBePublished:
            return DashboardLifecycleValidation.onCallPublishBlockedMessage
        case .builtInHasNoOverrideToReset:
            return "Built-in On call has no device-local customization to reset."
        case .persistenceFailed(let message):
            return message
        }
    }
}
