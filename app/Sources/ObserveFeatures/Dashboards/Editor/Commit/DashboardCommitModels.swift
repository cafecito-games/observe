// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Validated dry-run preview awaiting explicit user confirmation before `PUT /v1/dashboards/{name}`.
public struct DashboardPublishPreview: Sendable, Hashable {
    public let dashboardName: String
    public let title: String
    public let expectedRevision: Int64?
    public let candidateSnapshot: DashboardCompiledSnapshot
    public let dryRunOutcome: DashboardSubmissionOutcome
    public let sourceWasLocal: Bool

    /// `true` when this publish creates a brand-new server board (`expectedRevision == nil`).
    public var isCreate: Bool {
        expectedRevision == nil
    }

    public init(
        dashboardName: String,
        title: String,
        expectedRevision: Int64?,
        candidateSnapshot: DashboardCompiledSnapshot,
        dryRunOutcome: DashboardSubmissionOutcome,
        sourceWasLocal: Bool
    ) {
        self.dashboardName = dashboardName
        self.title = title
        self.expectedRevision = expectedRevision
        self.candidateSnapshot = candidateSnapshot
        self.dryRunOutcome = dryRunOutcome
        self.sourceWasLocal = sourceWasLocal
    }
}

/// Refetched server record and fresh dry-run diff awaiting a second explicit
/// `"Overwrite revision N"` confirmation before issuing an overwrite PUT.
public struct DashboardOverwritePreview: Sendable, Hashable {
    public let fetchedRecord: DashboardRecord
    public let dryRunOutcome: DashboardSubmissionOutcome
    public let candidateSnapshot: DashboardCompiledSnapshot

    public var targetRevision: Int64 {
        fetchedRecord.revision
    }

    public init(
        fetchedRecord: DashboardRecord,
        dryRunOutcome: DashboardSubmissionOutcome,
        candidateSnapshot: DashboardCompiledSnapshot
    ) {
        self.fetchedRecord = fetchedRecord
        self.dryRunOutcome = dryRunOutcome
        self.candidateSnapshot = candidateSnapshot
    }
}

/// Stage within the explicit two-choice HTTP 409 conflict resolution workflow.
public enum DashboardConflictStage: Sendable, Hashable {
    case choosing
    case confirmingReload
    case reloadingTheirs
    case fetchingForOverwrite
    case awaitingOverwriteConfirmation(DashboardOverwritePreview)
}

/// Active HTTP 409 conflict resolution state preserving the user's candidate edits verbatim.
public struct DashboardConflictResolutionState: Sendable, Hashable {
    public let metadata: DashboardConflictMetadata
    public let candidateSnapshot: DashboardCompiledSnapshot
    public let stage: DashboardConflictStage
    public let inlineErrorMessage: String?

    public init(
        metadata: DashboardConflictMetadata,
        candidateSnapshot: DashboardCompiledSnapshot,
        stage: DashboardConflictStage = .choosing,
        inlineErrorMessage: String? = nil
    ) {
        self.metadata = metadata
        self.candidateSnapshot = candidateSnapshot
        self.stage = stage
        self.inlineErrorMessage = inlineErrorMessage
    }
}

/// Categorized failure kinds surfaced by ``DashboardCommitController`` while always preserving the
/// user's working draft.
public enum DashboardCommitFailureKind: Sendable, Hashable {
    case blockedByLocalIssues
    case builtInPublishBlocked
    case offline
    case authRequired
    case pinningMismatch
    case localPersistence
    case malformedRefetch
    case serverError
    case other
}

/// Non-destructive commit failure payload.
public struct DashboardCommitFailure: Sendable, Hashable {
    public let kind: DashboardCommitFailureKind
    public let title: String
    public let message: String
    public let canSaveLocal: Bool
    public let requiresReenrollment: Bool

    public init(
        kind: DashboardCommitFailureKind,
        title: String,
        message: String,
        canSaveLocal: Bool,
        requiresReenrollment: Bool = false
    ) {
        self.kind = kind
        self.title = title
        self.message = message
        self.canSaveLocal = canSaveLocal
        self.requiresReenrollment = requiresReenrollment
    }
}

/// Truthful commit completion result distinguishing device-local saves, server publications, and
/// conflict reloads.
public enum DashboardCommitSuccess: Sendable, Hashable {
    case savedLocal(catalogID: DashboardCatalogID, isBuiltInOverride: Bool, message: String)
    case published(
        catalogID: DashboardCatalogID,
        record: DashboardRecord,
        preservedLocalFork: Bool,
        message: String
    )
    case reloadedTheirs(catalogID: DashboardCatalogID, record: DashboardRecord, message: String)

    public var message: String {
        switch self {
        case .savedLocal(_, _, let message),
            .published(_, _, _, let message),
            .reloadedTheirs(_, _, let message):
            return message
        }
    }
}

/// Active state of the Save Local / Publish / Validation / Conflict state machine (`#246`).
public enum DashboardCommitPhase: Sendable, Hashable {
    case idle
    case savingLocal
    case runningDryRun
    case awaitingPublishConfirmation(DashboardPublishPreview)
    case publishing(isOverwrite: Bool, targetRevision: Int64?)
    case reconcilingAmbiguousPublish
    case validationFailed(DashboardValidationFailure)
    case conflict(DashboardConflictResolutionState)
    case indeterminateOutcome(message: String, latestServerRecord: DashboardRecord?)
    case failure(DashboardCommitFailure)
    case succeeded(DashboardCommitSuccess)

    /// `true` while any network or persistence operation is actively in flight.
    public var isBusy: Bool {
        switch self {
        case .savingLocal,
            .runningDryRun,
            .publishing,
            .reconcilingAmbiguousPublish:
            return true
        case .conflict(let state):
            switch state.stage {
            case .reloadingTheirs, .fetchingForOverwrite:
                return true
            case .choosing, .confirmingReload, .awaitingOverwriteConfirmation:
                return false
            }
        case .idle,
            .awaitingPublishConfirmation,
            .validationFailed,
            .indeterminateOutcome,
            .failure,
            .succeeded:
            return false
        }
    }

    /// `true` when an interactive commit modal/sheet is currently presented and cancellable.
    public var hasPresentedModal: Bool {
        switch self {
        case .awaitingPublishConfirmation,
            .validationFailed,
            .conflict,
            .indeterminateOutcome:
            return true
        case .idle,
            .savingLocal,
            .runningDryRun,
            .publishing,
            .reconcilingAmbiguousPublish,
            .failure,
            .succeeded:
            return false
        }
    }
}
