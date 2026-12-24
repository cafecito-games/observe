// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` coordinator owning source-aware dashboard creation, lossless
/// duplication, local/published deletion with revision verification and ambiguous-outcome
/// reconciliation, and built-in *On call* override reset (`#247`).
@MainActor
@Observable
public final class DashboardLifecycleController {
    public let catalogStore: DashboardCatalogStore
    internal let dashboardService: any DashboardService
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    private let makeStableLocalID: @Sendable () -> String

    /// Current published-delete workflow state (idle when no published delete is active).
    public internal(set) var publishedDeletePhase: DashboardPublishedDeletePhase = .idle
    /// Most recent non-fatal lifecycle notice or failure message.
    public internal(set) var lastErrorMessage: String?

    @ObservationIgnored
    internal var deleteGeneration: UInt64 = 0
    @ObservationIgnored
    internal var activeDeleteTask: Task<Void, Never>?

    public init(
        catalogStore: DashboardCatalogStore,
        dashboardService: any DashboardService,
        makeStableLocalID: @escaping @Sendable () -> String = { UUID().uuidString.lowercased() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.catalogStore = catalogStore
        self.dashboardService = dashboardService
        self.makeStableLocalID = makeStableLocalID
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    deinit {
        activeDeleteTask?.cancel()
    }

    /// Cancels any in-flight published delete check or reconciliation without mutating catalog state.
    public func cancelPendingDelete() {
        deleteGeneration &+= 1
        activeDeleteTask?.cancel()
        activeDeleteTask = nil
        publishedDeletePhase = .idle
    }

    public func clearLastError() {
        lastErrorMessage = nil
    }

    // MARK: - Create New Board

    /// Creates a minimal valid version-1 LOCAL starter board from ``DashboardStarterFixture``,
    /// commits it atomically into ``DashboardCatalogStore``, and returns a ready edit session
    /// with the starter note widget selected.
    public func createNewBoard(
        title: String,
        storageName: String,
        project: String? = nil,
        acknowledgedPublishedCollision: Bool = false,
        hasActiveDirtyEditSession: Bool = false
    ) throws -> DashboardLifecycleCreateResult {
        let validation = try validateSubmissionIdentity(
            title: title,
            storageName: storageName,
            acknowledgedPublishedCollision: acknowledgedPublishedCollision,
            hasActiveDirtyEditSession: hasActiveDirtyEditSession
        )
        let starterJSON = try compileStarterJSON(validation: validation, project: project)
        let saved = try persistLocalRecord(rawJSON: starterJSON)
        let session = try DashboardEditSession(localRecord: saved)
        if let starterWidgetID = session.draft.sections.first?.rows.first?.widgets.first?.id {
            try? session.select(.widget(starterWidgetID))
        }
        lastErrorMessage = nil
        return DashboardLifecycleCreateResult(
            catalogID: DashboardCatalogID(source: .local, stableID: saved.stableID),
            record: saved,
            session: session
        )
    }

    // MARK: - Lossless Duplicate (Built-In, Local, Published)

    /// Clones any readable built-in, local, or published board losslessly through `#236`
    /// (preserving all unknown fields and unsupported widgets verbatim), changes only `dashboard`
    /// and `title`, persists a new unpublished LOCAL record, and returns its edit session.
    public func duplicateBoard(
        entry: DashboardCatalogEntry,
        newTitle: String,
        newStorageName: String,
        acknowledgedPublishedCollision: Bool = false,
        hasActiveDirtyEditSession: Bool = false
    ) throws -> DashboardLifecycleCreateResult {
        let validation = try validateSubmissionIdentity(
            title: newTitle,
            storageName: newStorageName,
            acknowledgedPublishedCollision: acknowledgedPublishedCollision,
            hasActiveDirtyEditSession: hasActiveDirtyEditSession
        )
        let sourceRawJSON = try extractLosslessBytes(from: entry)
        let duplicateSession = try buildLosslessDuplicateSession(
            sourceEntry: entry,
            sourceRawJSON: sourceRawJSON,
            validation: validation
        )
        let saved = try persistLocalRecord(rawJSON: duplicateSession.lastCompiledSnapshot.canonicalJSON)
        try duplicateSession.replaceBaseline(with: saved)
        lastErrorMessage = nil
        return DashboardLifecycleCreateResult(
            catalogID: DashboardCatalogID(source: .local, stableID: saved.stableID),
            record: saved,
            session: duplicateSession
        )
    }

    // MARK: - Delete Local Board

    /// Deletes ONLY the selected `.local` board by its stable ID. Built-in and published boards
    /// are rejected fail-closed; same-name published or built-in entries are untouched.
    public func deleteLocalBoard(
        entry: DashboardCatalogEntry,
        hasActiveDirtyEditSession: Bool = false
    ) throws {
        guard !hasActiveDirtyEditSession else {
            throw DashboardLifecycleError.activeDirtyEditSession
        }
        switch entry.source {
        case .builtIn:
            throw DashboardLifecycleError.builtInCannotBeDeleted
        case .published:
            throw DashboardLifecycleError.invalidInput(
                "Published dashboard '\(entry.dashboardName)' must be deleted through server confirmation."
            )
        case .local:
            do {
                try catalogStore.deleteLocalDashboard(id: entry.id)
                lastErrorMessage = nil
            } catch {
                let message = error.localizedDescription
                lastErrorMessage = message
                throw DashboardLifecycleError.persistenceFailed(message)
            }
        }
    }

    // MARK: - Reset Built-In On Call Override

    /// Atomically removes ONLY the device-local override for built-in *On call*, revealing the
    /// shipped definition without touching any published or ordinary local board named `on-call`.
    @discardableResult
    public func resetOnCallOverride(
        entry: DashboardCatalogEntry,
        hasActiveDirtyEditSession: Bool = false
    ) throws -> Bool {
        guard !hasActiveDirtyEditSession else {
            throw DashboardLifecycleError.activeDirtyEditSession
        }
        guard DashboardLifecycleValidation.isResetAllowed(for: entry) else {
            throw DashboardLifecycleError.builtInHasNoOverrideToReset
        }
        do {
            let removed = try catalogStore.resetBuiltInOverride(builtInID: BuiltInDashboards.onCallID)
            lastErrorMessage = nil
            return removed
        } catch {
            let message = error.localizedDescription
            lastErrorMessage = message
            throw DashboardLifecycleError.persistenceFailed(message)
        }
    }

    // MARK: - Private Helpers

    private func validateSubmissionIdentity(
        title: String,
        storageName: String,
        acknowledgedPublishedCollision: Bool,
        hasActiveDirtyEditSession: Bool
    ) throws -> DashboardBoardIdentityValidation {
        guard !hasActiveDirtyEditSession else {
            throw DashboardLifecycleError.activeDirtyEditSession
        }
        let validation = DashboardLifecycleValidation.validateBoardIdentity(
            title: title,
            storageName: storageName,
            catalogEntries: catalogStore.entries
        )
        if let titleError = validation.titleError {
            throw DashboardLifecycleError.invalidInput(titleError)
        }
        if let storageNameError = validation.storageNameError {
            throw DashboardLifecycleError.invalidInput(storageNameError)
        }
        if validation.requiresCollisionAcknowledgement, !acknowledgedPublishedCollision {
            throw DashboardLifecycleError.publishedCollisionNotAcknowledged(name: validation.storageName)
        }
        return validation
    }

    private func compileStarterJSON(
        validation: DashboardBoardIdentityValidation,
        project: String?
    ) throws -> Data {
        do {
            return try DashboardStarterFixture.makeCanonicalJSON(
                name: validation.storageName,
                title: validation.trimmedTitle,
                project: project
            )
        } catch {
            throw DashboardLifecycleError.invalidInput(error.localizedDescription)
        }
    }

    private func buildLosslessDuplicateSession(
        sourceEntry: DashboardCatalogEntry,
        sourceRawJSON: Data,
        validation: DashboardBoardIdentityValidation
    ) throws -> DashboardEditSession {
        do {
            let duplicateSession = try DashboardEditSession.makeDuplicate(
                from: sourceRawJSON,
                newName: validation.storageName,
                newTitle: validation.trimmedTitle,
                sourceCatalogID: sourceEntry.id
            )
            _ = try duplicateSession.compile()
            return duplicateSession
        } catch {
            throw DashboardLifecycleError.sourceNotReadable(
                name: sourceEntry.dashboardName,
                reason: error.localizedDescription
            )
        }
    }

    private func persistLocalRecord(rawJSON: Data) throws -> LocalDashboardRecord {
        do {
            return try catalogStore.upsertLocalDashboard(
                stableID: makeStableLocalID(),
                rawJSON: rawJSON,
                isBuiltInOverride: false
            )
        } catch {
            let message = error.localizedDescription
            lastErrorMessage = message
            throw DashboardLifecycleError.persistenceFailed(message)
        }
    }

    private func extractLosslessBytes(from entry: DashboardCatalogEntry) throws -> Data {
        switch entry.source {
        case .published:
            guard let record = entry.publishedRecord else {
                throw DashboardLifecycleError.sourceNotReadable(
                    name: entry.dashboardName,
                    reason: "Published dashboard has not finished loading."
                )
            }
            return record.rawDocumentJSON
        case .local, .builtIn:
            if let localRawJSON = entry.localRawJSON {
                return localRawJSON
            }
            if let document = entry.effectiveDocument {
                return document.rawJSON
            }
            throw DashboardLifecycleError.sourceNotReadable(
                name: entry.dashboardName,
                reason: "Dashboard has no readable document bytes."
            )
        }
    }
}
