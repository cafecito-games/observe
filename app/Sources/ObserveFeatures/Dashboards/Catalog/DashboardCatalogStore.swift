// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` catalog store merging the synthesized built-in *On call* dashboard,
/// device-local SwiftData dashboards, and revision-aware server-published dashboards for one
/// active enrolled server profile.
@MainActor
@Observable
public final class DashboardCatalogStore {
    /// Maximum number of concurrent `GET /v1/dashboards/{name}` hydration requests issued during
    /// Phase 2 of catalog refresh.
    public static let maxHydrationConcurrency = 4

    public private(set) var serverProfileID: String
    public internal(set) var catalogState: Loadable<[DashboardCatalogEntry]> = .idle
    public internal(set) var publishedListState: Loadable<[DashboardSummary]> = .idle
    public internal(set) var localStorageError: ObserveError?
    public internal(set) var publishedRefreshError: ObserveError?
    public internal(set) var isRefreshing: Bool = false

    @ObservationIgnored
    internal var dashboardService: any DashboardService
    @ObservationIgnored
    internal var localRepository: (any LocalDashboardRepository)?
    @ObservationIgnored
    internal let localRepositoryFactory: (@MainActor () throws -> any LocalDashboardRepository)?
    @ObservationIgnored
    internal let builtInOnCallFixture: @Sendable () -> Data
    @ObservationIgnored
    internal let now: @Sendable () -> Date
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored
    internal var refreshGeneration: UInt64 = 0
    @ObservationIgnored
    internal var activeRefreshTask: Task<Void, Never>?
    @ObservationIgnored
    internal var perEntryHydrationGeneration: [String: UInt64] = [:]
    @ObservationIgnored
    internal var activeEntryHydrationTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored
    internal let hydrationLimiter = HydrationConcurrencyLimiter(
        maxPermits: DashboardCatalogStore.maxHydrationConcurrency
    )

    @ObservationIgnored
    internal var cachedLocalRecords: [LocalDashboardRecord] = []
    @ObservationIgnored
    internal var hasLoadedLocalRecords: Bool = false
    @ObservationIgnored
    internal var latestPublishedSummaries: [String: DashboardSummary] = [:]
    @ObservationIgnored
    internal var publishedEntryStates: [String: PublishedEntryState] = [:]
    @ObservationIgnored
    internal var publishedRecordCache: [PublishedDocumentCacheKey: DashboardRecord] = [:]

    /// Initializes a catalog store backed by an already-opened ``LocalDashboardRepository``.
    public init(
        serverProfileID: String,
        dashboardService: any DashboardService,
        localRepository: any LocalDashboardRepository,
        builtInOnCallFixture: @escaping @Sendable () -> Data = { BuiltInDashboards.onCallRawJSON },
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.serverProfileID = serverProfileID
        self.dashboardService = dashboardService
        self.localRepository = localRepository
        self.localRepositoryFactory = nil
        self.builtInOnCallFixture = builtInOnCallFixture
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    /// Initializes a catalog store by attempting to open local persistence via `openLocalRepository`.
    ///
    /// Fails closed if opening throws: records ``localStorageError`` and sets ``catalogState`` to
    /// `.failed` without ever substituting an ephemeral in-memory store.
    public init(
        serverProfileID: String,
        dashboardService: any DashboardService,
        openLocalRepository: @escaping @MainActor () throws -> any LocalDashboardRepository,
        builtInOnCallFixture: @escaping @Sendable () -> Data = { BuiltInDashboards.onCallRawJSON },
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.serverProfileID = serverProfileID
        self.dashboardService = dashboardService
        self.localRepositoryFactory = openLocalRepository
        self.builtInOnCallFixture = builtInOnCallFixture
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired

        do {
            self.localRepository = try openLocalRepository()
        } catch {
            let storageError = Self.classifyStorageError(error)
            self.localRepository = nil
            self.localStorageError = storageError
            self.catalogState = .failed(storageError)
        }
    }

    deinit {
        activeRefreshTask?.cancel()
        for task in activeEntryHydrationTasks.values {
            task.cancel()
        }
    }

    // MARK: - Derived State

    /// Current deterministically ordered merged catalog entries, or empty while idle/failed.
    public var entries: [DashboardCatalogEntry] {
        catalogState.value ?? []
    }

    /// Looks up a catalog entry by its composite `(source, stableID)` identity.
    public func entry(for id: DashboardCatalogID) -> DashboardCatalogEntry? {
        entries.first { $0.id == id }
    }

    /// Convenience accessor for the synthesized built-in *On call* catalog entry.
    public var builtInOnCallEntry: DashboardCatalogEntry? {
        entry(for: .builtInOnCall)
    }

    // MARK: - Loading Lifecycle

    /// Loads the catalog when `.idle`, when published boards have not yet been loaded, or when an
    /// earlier load was interrupted before completing.
    public func loadIfNeeded() async {
        guard activeRefreshTask == nil, localStorageError == nil else {
            return
        }
        guard catalogState.isIdle || catalogState.isLoading || publishedListState.isIdle else {
            return
        }
        await load()
    }

    /// Loads built-in, local, and published dashboards without invalidating the service TTL cache.
    public func load() async {
        await runCatalogRefresh(invalidateServiceCache: false)
    }

    /// Invalidates the dashboard service cache and runs a two-phase catalog refresh while reusing
    /// unchanged `(name, revision)` hydrated documents and retaining last-good documents on failure.
    public func refresh() async {
        await runCatalogRefresh(invalidateServiceCache: true)
    }

    /// Retries loading after a storage or catalog failure.
    public func retry() async {
        await refresh()
    }

    /// Re-reads local dashboards and built-in overrides from the local repository without issuing
    /// network requests, updating the merged catalog immediately.
    public func reloadLocalEntries() {
        guard ensureLocalRepositoryOpen() else {
            return
        }
        do {
            try loadLocalRecordsFromRepository()
            if !publishedListState.isFailed {
                rebuildAndPublishCatalog()
            }
        } catch {
            failLocalStorage(with: error)
        }
    }

    /// Retries hydrating a single published entry (or reloads local storage for local/built-in entries).
    public func retryEntry(id: DashboardCatalogID) async {
        switch id.source {
        case .builtIn, .local:
            reloadLocalEntries()
        case .published:
            guard let summary = latestPublishedSummaries[id.stableID] else {
                await refresh()
                return
            }
            await hydrateSinglePublishedEntry(summary: summary)
        }
    }

    /// Switches the catalog store to another enrolled server profile, cancelling all in-flight
    /// requests and clearing every cached local record, published summary, and hydrated document so
    /// no state from the previous server can leak.
    public func switchServer(
        serverProfileID: String,
        dashboardService: any DashboardService
    ) {
        cancelAllActiveWork()
        self.serverProfileID = serverProfileID
        self.dashboardService = dashboardService
        clearInMemoryCatalogState()
        if let localStorageError, localRepository == nil {
            catalogState = .failed(localStorageError)
        } else {
            catalogState = .idle
        }
    }
}
