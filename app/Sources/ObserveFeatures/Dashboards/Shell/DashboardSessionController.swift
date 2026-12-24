// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// Pluggable indicator resolver signature so future widget packages can override or enrich
/// sidebar alert status resolution without changing shell views.
public typealias DashboardAlertIndicatorResolverClosure =
    @Sendable (
        DashboardCatalogEntry,
        Loadable<AlertsSnapshot>,
        DashboardViewerState,
        DashboardMetricDiscovery
    ) -> DashboardBoardAlertIndicator

/// `@MainActor @Observable` server-session-scoped owner for ``DashboardCatalogStore``,
/// per-board ``DashboardStore`` instances, and shared sidebar alert-indicator evidence.
///
/// Created once per active server session by ``ObserveAppShellStore`` and disposed atomically
/// on server switch, token revocation, certificate mismatch, or server removal so no board store,
/// catalog hydration task, polling loop, or SSE log stream leaks across sessions.
@MainActor
@Observable
public final class DashboardSessionController {
    public let serverProfileID: String
    public let catalogStore: DashboardCatalogStore
    public let glanceController: DashboardGlanceController
    public let editSceneController: DashboardEditSceneController
    public private(set) var alertsEvidenceState: Loadable<AlertsSnapshot> = .idle
    public private(set) var isDisposed: Bool = false

    @ObservationIgnored
    private let services: ObserveServiceContainer
    @ObservationIgnored
    private let alertHistoryLimit: Int?
    @ObservationIgnored
    private let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    private let indicatorResolver: DashboardAlertIndicatorResolverClosure
    @ObservationIgnored
    private var boardStores: [DashboardCatalogID: DashboardStore] = [:]
    @ObservationIgnored
    private var alertsGeneration: UInt64 = 0
    @ObservationIgnored
    private var activeAlertsTask: Task<Void, Never>?

    public init(
        serverProfileID: String,
        services: ObserveServiceContainer,
        openLocalRepository: @escaping @MainActor () throws -> any LocalDashboardRepository = {
            try SwiftDataLocalDashboardRepository.openSharedPersistent()
        },
        alertHistoryLimit: Int? = AlertsStore.defaultHistoryLimit,
        indicatorResolver: @escaping DashboardAlertIndicatorResolverClosure =
            DashboardBoardAlertIndicatorResolver.resolve(entry:alertsState:viewerState:metricDiscovery:),
        glanceController: DashboardGlanceController? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.serverProfileID = serverProfileID
        self.services = services
        self.alertHistoryLimit = alertHistoryLimit
        self.indicatorResolver = indicatorResolver
        self.glanceController = glanceController ?? DashboardGlanceController()
        self.onReenrollmentRequired = onReenrollmentRequired
        let catalog = DashboardCatalogStore(
            serverProfileID: serverProfileID,
            dashboardService: services.dashboards,
            openLocalRepository: openLocalRepository,
            onReenrollmentRequired: onReenrollmentRequired
        )
        self.catalogStore = catalog
        self.editSceneController = DashboardEditSceneController(
            catalogStore: catalog,
            services: services,
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    deinit {
        activeAlertsTask?.cancel()
    }

    // MARK: - Board Store Lifecycle

    /// Returns a session-scoped ``DashboardStore`` for `boardID`, preserving viewer controls and
    /// runtime data across drill-down navigation, tab switches, and compact/regular layout changes.
    public func boardStore(for boardID: DashboardCatalogID) -> DashboardStore {
        if let existing = boardStores[boardID] {
            return existing
        }

        let store = DashboardStore(
            boardID: boardID,
            catalogStore: catalogStore,
            services: services,
            alertHistoryLimit: alertHistoryLimit,
            onReenrollmentRequired: onReenrollmentRequired
        )
        if !isDisposed {
            boardStores[boardID] = store
        }
        return store
    }

    /// Synchronizes all cached ``DashboardStore`` instances with the latest ``catalogStore`` entries.
    public func syncBoardStoresFromCatalog() {
        guard !isDisposed else {
            return
        }
        for store in boardStores.values {
            store.syncFromCatalog(triggerExecutionIfChanged: true)
        }
    }

    /// Disposes cached stores for boards removed from the loaded catalog except `keeping`.
    public func pruneRemovedBoardStores(keeping selectedBoardID: DashboardCatalogID) {
        guard !isDisposed, catalogStore.catalogState.isLoaded else {
            return
        }
        let validIDs = Set(catalogStore.entries.map(\.id))
        let staleIDs = boardStores.keys.filter { id in
            id != selectedBoardID && !validIDs.contains(id)
        }
        for staleID in staleIDs {
            if glanceController.activeBoardID == staleID {
                glanceController.exit(reason: .boardSwitch)
            }
            if let removed = boardStores.removeValue(forKey: staleID) {
                removed.onDisappear()
            }
        }
    }

    // MARK: - Catalog & Alert Evidence Loading

    /// Loads the merged dashboard catalog and shared alert indicator evidence if not yet loaded.
    public func loadCatalogIfNeeded() async {
        guard !isDisposed else {
            return
        }
        async let catalogWork: Void = catalogStore.loadIfNeeded()
        async let alertsWork: Void = loadAlertsEvidenceIfNeeded()
        _ = await (catalogWork, alertsWork)
        syncBoardStoresFromCatalog()
    }

    /// Performs an explicit user refresh of the dashboard catalog and alert indicator evidence.
    public func refreshCatalog() async {
        guard !isDisposed else {
            return
        }
        async let catalogWork: Void = catalogStore.refresh()
        async let alertsWork: Void = refreshAlertsEvidence(invalidateCache: true)
        _ = await (catalogWork, alertsWork)
        syncBoardStoresFromCatalog()
    }

    /// Retries loading the catalog and alert evidence after a failure.
    public func retryCatalog() async {
        await refreshCatalog()
    }

    /// Computes the four-state sidebar/catalog alert indicator for `entry`.
    public func alertIndicator(for entry: DashboardCatalogEntry) -> DashboardBoardAlertIndicator {
        let boardStore = boardStores[entry.id]
        let effectiveAlertsState = resolveEffectiveAlertsState(for: boardStore)
        return indicatorResolver(
            entry,
            effectiveAlertsState,
            boardStore?.viewerState ?? DashboardViewerState(),
            boardStore?.metricDiscovery ?? DashboardMetricDiscovery()
        )
    }

    /// Resolves a valid catalog selection when the catalog is loaded, falling back to built-in
    /// *On call* if `current` no longer exists.
    public func resolveValidSelection(current: DashboardCatalogID) -> DashboardCatalogID {
        guard catalogStore.catalogState.isLoaded else {
            return current
        }
        if catalogStore.entry(for: current) != nil {
            return current
        }
        if let onCall = catalogStore.builtInOnCallEntry {
            return onCall.id
        }
        return catalogStore.entries.first?.id ?? .builtInOnCall
    }

    /// Immediately cancels all catalog hydration, alert indicator fetches, board polling loops,
    /// unary telemetry tasks, and SSE log streams owned by this session.
    public func dispose() {
        guard !isDisposed else {
            return
        }
        isDisposed = true
        editSceneController.dispose()
        glanceController.exit(reason: .serverSwitch)
        alertsGeneration &+= 1
        activeAlertsTask?.cancel()
        activeAlertsTask = nil
        catalogStore.cancelAllActiveWork()
        for store in boardStores.values {
            store.onDisappear()
        }
        boardStores.removeAll()
    }

    // MARK: - Private Helpers

    private func resolveEffectiveAlertsState(for boardStore: DashboardStore?) -> Loadable<AlertsSnapshot> {
        if alertsEvidenceState.isLoading || alertsEvidenceState.isFailed {
            return alertsEvidenceState
        }
        if let boardStore, let override = resolveBoardAlertsOverride(for: boardStore) {
            return override
        }
        return alertsEvidenceState
    }

    private func resolveBoardAlertsOverride(for boardStore: DashboardStore) -> Loadable<AlertsSnapshot>? {
        guard let boardEntry = boardStore.requestState(for: .alerts(CanonicalAlertRequest())) else {
            return nil
        }
        if let refreshError = boardEntry.refreshError {
            return .failed(refreshError)
        }
        guard let boardAlerts = boardStore.alertsRequestState else {
            return nil
        }
        switch boardAlerts {
        case .failed:
            return boardAlerts
        case .loaded:
            return (boardStore.isVisible || alertsEvidenceState.isIdle) ? boardAlerts : nil
        case .loading:
            return (boardStore.isVisible && !alertsEvidenceState.isLoaded) ? boardAlerts : nil
        case .idle:
            return nil
        }
    }

    private func loadAlertsEvidenceIfNeeded() async {
        guard !isDisposed else {
            return
        }
        if let existingTask = activeAlertsTask {
            await existingTask.value
            return
        }
        guard alertsEvidenceState.isIdle || alertsEvidenceState.isFailed else {
            return
        }
        await refreshAlertsEvidence(invalidateCache: false)
    }

    private func refreshAlertsEvidence(invalidateCache: Bool) async {
        guard !isDisposed else {
            return
        }
        alertsGeneration &+= 1
        let generation = alertsGeneration
        activeAlertsTask?.cancel()
        alertsEvidenceState = .loading

        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            defer {
                if self.alertsGeneration == generation {
                    self.activeAlertsTask = nil
                }
            }
            do {
                if invalidateCache {
                    await self.services.alerts.invalidateCache()
                }
                guard !self.isDisposed, !Task.isCancelled, self.alertsGeneration == generation else {
                    return
                }
                let snapshot = try await self.services.alerts.fetchAlerts(
                    historyLimit: self.alertHistoryLimit
                )
                guard !self.isDisposed, !Task.isCancelled, self.alertsGeneration == generation else {
                    return
                }
                self.alertsEvidenceState = .loaded(snapshot)
            } catch {
                guard !self.isDisposed, !Task.isCancelled, self.alertsGeneration == generation else {
                    return
                }
                let observeError = DashboardCatalogStore.classifyObserveError(error)
                self.alertsEvidenceState = .failed(observeError)
                if observeError.requiresReenrollment {
                    self.onReenrollmentRequired?(observeError)
                }
            }
        }

        activeAlertsTask = task
        await task.value
    }
}

extension DashboardSessionController {
    /// Returns the existing cached ``DashboardStore`` for `boardID`, if one has been created.
    public func existingBoardStore(for boardID: DashboardCatalogID) -> DashboardStore? {
        boardStores[boardID]
    }

    /// Composite catalog IDs currently backed by cached ``DashboardStore`` instances in this session.
    public var cachedBoardIDs: Set<DashboardCatalogID> {
        Set(boardStores.keys)
    }

    /// Number of cached ``DashboardStore`` instances owned by this session.
    public var cachedBoardCount: Int {
        boardStores.count
    }
}
