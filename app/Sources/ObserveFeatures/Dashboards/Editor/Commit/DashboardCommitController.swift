// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` commit state machine separating offline-capable device-local saves
/// (**Save on This iPad**) from dry-run-gated, revision-checked server publication (**Publish**)
/// with structured 422 navigation, explicit two-choice 409 conflict resolution, and ambiguous PUT
/// transport reconciliation (`#246`).
///
/// Never logs dashboard document contents and never automatically retries mutating requests.
@MainActor
@Observable
public final class DashboardCommitController {
    public let session: DashboardEditSession
    public let catalogStore: DashboardCatalogStore
    public let findingNavigator: DashboardValidationFindingNavigator

    /// Composite catalog identity currently targeted by this edit session.
    /// Explicitly transitions when a published board forks locally or a local board publishes.
    public internal(set) var activeCatalogID: DashboardCatalogID
    /// Current state of the commit workflow.
    public internal(set) var phase: DashboardCommitPhase = .idle
    /// Most recent server connectivity or authentication status affecting Publish availability.
    public internal(set) var publishTransportStatus: DashboardCommitFailure?
    /// Most recent successful commit notice displayed non-destructively in the edit shell.
    public internal(set) var lastSuccessBanner: DashboardCommitSuccess?

    @ObservationIgnored
    internal let dashboardService: any DashboardService
    @ObservationIgnored
    internal let makeStableLocalID: @Sendable () -> String
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    internal let onCatalogSelectionUpdated: (@MainActor (DashboardCatalogID) -> Void)?
    @ObservationIgnored
    internal let onAnnouncement: (@MainActor (String) -> Void)?

    @ObservationIgnored
    internal var commitGeneration: UInt64 = 0
    @ObservationIgnored
    internal var activeTask: Task<Void, Never>?

    public init(
        session: DashboardEditSession,
        activeCatalogID: DashboardCatalogID,
        catalogStore: DashboardCatalogStore,
        dashboardService: any DashboardService,
        findingNavigator: DashboardValidationFindingNavigator,
        makeStableLocalID: @escaping @Sendable () -> String = { UUID().uuidString.lowercased() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onCatalogSelectionUpdated: (@MainActor (DashboardCatalogID) -> Void)? = nil,
        onAnnouncement: (@MainActor (String) -> Void)? = nil
    ) {
        self.session = session
        self.activeCatalogID = activeCatalogID
        self.catalogStore = catalogStore
        self.dashboardService = dashboardService
        self.findingNavigator = findingNavigator
        self.makeStableLocalID = makeStableLocalID
        self.onReenrollmentRequired = onReenrollmentRequired
        self.onCatalogSelectionUpdated = onCatalogSelectionUpdated
        self.onAnnouncement = onAnnouncement
    }

    deinit {
        activeTask?.cancel()
    }

    /// `true` when Publish is structurally permitted for the active board source (false for *On call*).
    public var isPublishSupportedForCurrentSource: Bool {
        DashboardLifecycleValidation.isPublishAllowed(for: session.origin.source)
    }

    /// Cancels any in-flight dry-run, publish, reload, or reconciliation task and returns to `.idle`
    /// without mutating ``session`` or deleting candidate edits.
    public func cancelAllWork() {
        commitGeneration &+= 1
        activeTask?.cancel()
        activeTask = nil
        if phase != .idle {
            phase = .idle
        }
    }

    /// Non-destructively dismisses any open validation, conflict, failure, or confirmation state.
    public func dismissModalOrBanner() {
        commitGeneration &+= 1
        activeTask?.cancel()
        activeTask = nil
        phase = .idle
    }

    /// Clears the transient success notice banner.
    public func clearSuccessBanner() {
        lastSuccessBanner = nil
    }

    // MARK: - Save on This iPad (Offline-Capable Atomic Local Upsert)

    /// Atomically persists the current canonical draft to `#225` local storage under the active
    /// server profile with zero network requirement.
    ///
    /// - Editing `.local` updates its stable local ID in place.
    /// - Editing `.published` creates/updates a separate `.local` fork without modifying the published entry.
    /// - Editing `.builtIn` *On call* upserts its built-in override while keeping the `BUILT-IN` identity.
    @discardableResult
    public func saveLocal(
        uncommittedControlErrors: [DashboardEditSelection: String] = [:]
    ) -> Bool {
        guard !phase.isBusy else { return false }
        guard
            let snapshot = validateAndCompileForCommit(
                uncommittedControlErrors: uncommittedControlErrors,
                actionVerb: "Saving"
            )
        else {
            return false
        }

        phase = .savingLocal
        let target = resolveLocalSaveTarget()
        do {
            let saved = try catalogStore.upsertLocalDashboard(
                stableID: target.stableID,
                rawJSON: snapshot.canonicalJSON,
                isBuiltInOverride: target.isBuiltInOverride
            )
            try session.replaceBaseline(with: saved, selection: session.selection)
            completeLocalSave(saved)
            return true
        } catch {
            phase = .failure(
                DashboardCommitFailure(
                    kind: .localPersistence,
                    title: "Save on This \(ObserveDeviceNoun.current) Failed",
                    message: error.localizedDescription,
                    canSaveLocal: true
                )
            )
            onAnnouncement?("Save on this \(ObserveDeviceNoun.current) failed")
            return false
        }
    }

    internal func validateAndCompileForCommit(
        uncommittedControlErrors: [DashboardEditSelection: String],
        actionVerb: String
    ) -> DashboardCompiledSnapshot? {
        let blocking = DashboardGlobalLocalValidator.blockingIssues(
            for: session,
            uncommittedControlErrors: uncommittedControlErrors
        )
        if let firstIssue = blocking.first {
            if session.isSelectionValid(firstIssue.selection) {
                try? session.select(firstIssue.selection)
            }
            phase = .failure(
                DashboardCommitFailure(
                    kind: .blockedByLocalIssues,
                    title: "Fix Local Issues Before \(actionVerb)",
                    message: firstIssue.message,
                    canSaveLocal: false
                )
            )
            onAnnouncement?("Cannot proceed: \(firstIssue.message)")
            return nil
        }

        do {
            return try session.compile()
        } catch {
            phase = .failure(
                DashboardCommitFailure(
                    kind: .blockedByLocalIssues,
                    title: "Cannot Compile Dashboard",
                    message: error.localizedDescription,
                    canSaveLocal: false
                )
            )
            return nil
        }
    }

    private func completeLocalSave(_ saved: LocalDashboardRecord) {
        let nextCatalogID: DashboardCatalogID =
            saved.isBuiltInOverride
            ? DashboardCatalogID(source: .builtIn, stableID: saved.stableID)
            : DashboardCatalogID(source: .local, stableID: saved.stableID)
        activeCatalogID = nextCatalogID
        onCatalogSelectionUpdated?(nextCatalogID)

        let success = DashboardCommitSuccess.savedLocal(
            catalogID: nextCatalogID,
            isBuiltInOverride: saved.isBuiltInOverride,
            message: "Saved on this \(ObserveDeviceNoun.current)."
        )
        lastSuccessBanner = success
        phase = .succeeded(success)
        onAnnouncement?("Saved on this \(ObserveDeviceNoun.current).")
    }

    // MARK: - Internal Target & Error Classification Helpers

    private func resolveLocalSaveTarget() -> (stableID: String, isBuiltInOverride: Bool) {
        switch session.origin {
        case .builtIn(let stableID, _):
            return (stableID: stableID, isBuiltInOverride: true)
        case .local(let record):
            return (stableID: record.stableID, isBuiltInOverride: false)
        case .published:
            if let existingLocalFork = catalogStore.entries.first(where: {
                $0.source == .local && $0.dashboardName == session.dashboardName
            }) {
                return (stableID: existingLocalFork.stableID, isBuiltInOverride: false)
            }
            return (stableID: makeStableLocalID(), isBuiltInOverride: false)
        case .newBoard, .duplicate:
            if activeCatalogID.source == .local {
                return (stableID: activeCatalogID.stableID, isBuiltInOverride: false)
            }
            return (stableID: makeStableLocalID(), isBuiltInOverride: false)
        }
    }

    internal func classifyTransportFailure(_ observeError: ObserveError) -> DashboardCommitFailure {
        switch observeError {
        case .fingerprintMismatch:
            return DashboardCommitFailure(
                kind: .pinningMismatch,
                title: "Certificate Pin Mismatch",
                message: observeError.localizedDescription,
                canSaveLocal: true,
                requiresReenrollment: true
            )
        case .unauthorized:
            return DashboardCommitFailure(
                kind: .authRequired,
                title: "Authentication Required",
                message: observeError.localizedDescription,
                canSaveLocal: true,
                requiresReenrollment: true
            )
        case .unreachable:
            return DashboardCommitFailure(
                kind: .offline,
                title: "Server Offline",
                message:
                    "\(observeError.localizedDescription) You can still Save on This \(ObserveDeviceNoun.current).",
                canSaveLocal: true
            )
        case .serverError:
            return DashboardCommitFailure(
                kind: .serverError,
                title: "Server Error",
                message: observeError.localizedDescription,
                canSaveLocal: true
            )
        default:
            return DashboardCommitFailure(
                kind: .other,
                title: "Publish Failed",
                message: observeError.localizedDescription,
                canSaveLocal: true,
                requiresReenrollment: observeError.requiresReenrollment
            )
        }
    }
}

extension DashboardCommitController: CustomStringConvertible, CustomDebugStringConvertible {
    public nonisolated var description: String {
        "DashboardCommitController(redacted)"
    }

    public nonisolated var debugDescription: String {
        "DashboardCommitController(redacted)"
    }
}
