// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store backing the **Traces** tab root screen.
///
/// Executes server-filtered, cursor-paginated `GET /v1/traces` queries and contextual
/// `GET /v1/traces/facets` discovery from a single immutable ``TraceFilterState`` snapshot.
/// Direct trace-ID lookup stays completely isolated from the list filter and never mutates
/// active query or cache identity.
@MainActor
@Observable
public final class TracesListStore {
    public static let defaultLimit = 50
    public static let defaultSearchDebounce: Duration = .milliseconds(300)
    public static let defaultPaginationThreshold = 5

    public static let unsupportedTracesMessage =
        "This Observe server does not support aggregated trace summaries (/v1/traces). "
        + "Upgrade observe-server to enable trace filtering and contextual facets."

    public static let unsupportedFacetsMessage =
        "This Observe server does not support contextual trace facets (/v1/traces/facets). "
        + "You can still enter filter values manually."

    public internal(set) var serverID: String?
    public internal(set) var serverURL: URL?
    public let limit: Int

    public internal(set) var filter: TraceFilterState
    public var searchText: String
    public internal(set) var state: Loadable<[TraceSummary]> = .idle
    public internal(set) var summaries: [TraceSummary] = []
    public internal(set) var listCoverage: TraceQueryCoverage?
    public internal(set) var nextCursor: String?
    public internal(set) var hasMore: Bool = false
    public internal(set) var paginationState: TracePaginationState = .idle
    public internal(set) var isRefreshing: Bool = false
    public internal(set) var refreshError: ObserveError?
    public internal(set) var unsupportedServerMessage: String?
    public internal(set) var facets: TraceFacetDiscoveryState = TraceFacetDiscoveryState()

    /// Isolated direct trace-ID lookup input; never alters ``filter``, ``summaries``, or queries.
    public var directTraceIDInput: String = ""
    public internal(set) var directTraceIDValidation: TraceDirectLookupValidation = .valid

    @ObservationIgnored
    internal var traceService: any TraceService
    @ObservationIgnored
    internal let searchDebounceDuration: Duration
    @ObservationIgnored
    internal let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored
    internal let now: @Sendable () -> Date
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored
    internal var resultsGeneration: UInt64 = 0
    @ObservationIgnored
    internal var facetsGeneration: UInt64 = 0
    @ObservationIgnored
    internal var searchDebounceGeneration: UInt64 = 0
    @ObservationIgnored
    internal var seenCursors: Set<String> = []
    @ObservationIgnored
    internal var activeWindowTimeRange: TimeRange?

    @ObservationIgnored
    internal var activeResultsTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activePaginationTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activeFacetsTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activeSearchDebounceTask: Task<Void, Never>?

    public init(
        traceService: any TraceService,
        timeRange: TimeRange = .last1Hour,
        serverID: String? = nil,
        serverURL: URL? = nil,
        project: String? = nil,
        limit: Int = TracesListStore.defaultLimit,
        searchDebounceDuration: Duration = TracesListStore.defaultSearchDebounce,
        sleep: @escaping @Sendable (Duration) async throws -> Void = { duration in
            try await Task.sleep(for: duration)
        },
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.traceService = traceService
        self.serverID = serverID
        self.serverURL = serverURL
        self.limit = min(max(1, limit), TraceQueryEncoder.maxPageLimit)
        self.filter = TraceFilterState(timeRange: timeRange, project: project)
        self.searchText = ""
        self.searchDebounceDuration = searchDebounceDuration
        self.sleep = sleep
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    deinit {
        activeResultsTask?.cancel()
        activePaginationTask?.cancel()
        activeFacetsTask?.cancel()
        activeSearchDebounceTask?.cancel()
    }

    // MARK: - Derived State

    /// Active global time range governing both summary queries and contextual facets.
    public var timeRange: TimeRange {
        filter.timeRange
    }

    /// `true` when the loaded trace list reflects partial recent-window search coverage.
    public var hasPartialListCoverage: Bool {
        listCoverage?.isPartial == true
    }

    /// `true` when the store holds loaded trace rows or loaded coverage metadata that should be
    /// preserved across a failing pull-to-refresh.
    internal var hasPreservableLoadedState: Bool {
        !summaries.isEmpty || (state.isLoaded && listCoverage != nil)
    }

    /// `true` when the server reported that `/v1/traces` is unsupported.
    public var isUnsupportedServer: Bool {
        unsupportedServerMessage != nil
    }

    /// Formats a trace summary's last activity timestamp relative to the injectable clock.
    public func relativeTimestamp(for summary: TraceSummary) -> String {
        ObserveRelativeTimestampFormatter.format(summary.lastActivityAt, relativeTo: now())
    }

    /// Returns `true` when scrolling onto `traceID` should trigger ``loadNextPage()``.
    public func shouldLoadMore(
        for traceID: String,
        threshold: Int = TracesListStore.defaultPaginationThreshold
    ) -> Bool {
        guard hasMore,
            paginationState == .idle,
            !isRefreshing,
            activeResultsTask == nil,
            activePaginationTask == nil,
            !summaries.isEmpty
        else {
            return false
        }
        let clampedThreshold = max(1, threshold)
        let triggerIndex = max(0, summaries.count - clampedThreshold)
        guard let itemIndex = summaries.firstIndex(where: { $0.traceID == traceID }) else {
            return false
        }
        return itemIndex >= triggerIndex
    }

    // MARK: - Lifecycle

    /// Loads the first page and contextual facets when ``state`` is `.idle` or was interrupted,
    /// and resumes cancelled/idle contextual facets when returning to an already-loaded list.
    public func loadIfNeeded() async {
        let hasOrphanedLoadingState = state.isLoading && activeResultsTask == nil
        if state.isIdle || hasOrphanedLoadingState {
            await load()
            return
        }
        let hasPendingFacets =
            facets.status == .idle || (facets.status == .loading && activeFacetsTask == nil)
        if state.isLoaded && !isUnsupportedServer && hasPendingFacets && activeFacetsTask == nil {
            await retryFacets()
        }
    }

    /// Fetches the first page of trace summaries and contextual facets for the active ``filter``.
    public func load() async {
        await reloadResultsAndFacets(preserveLoadedState: false)
    }

    /// Invalidates trace list and facet caches (preserving trace detail cache) and reloads while
    /// keeping last-good rows and coverage visible until the replacement first page succeeds.
    public func refresh() async {
        reconcilePendingSearchTextIntoFilter()
        isRefreshing = true
        await traceService.invalidateTraceListCaches()
        await reloadResultsAndFacets(preserveLoadedState: hasPreservableLoadedState)
        isRefreshing = false
    }

    /// Retries loading both first page and contextual facets after a failure.
    public func retry() async {
        await load()
    }

    /// Cancels all in-flight list, pagination, facet, and debounce tasks and invalidates generations.
    public func cancelPendingWork() {
        resultsGeneration &+= 1
        facetsGeneration &+= 1
        searchDebounceGeneration &+= 1

        activeResultsTask?.cancel()
        activeResultsTask = nil
        activePaginationTask?.cancel()
        activePaginationTask = nil
        activeFacetsTask?.cancel()
        activeFacetsTask = nil
        activeSearchDebounceTask?.cancel()
        activeSearchDebounceTask = nil

        isRefreshing = false
        if paginationState == .loadingMore {
            paginationState = .idle
        }
        if facets.status == .loading {
            facets = TraceFacetDiscoveryState(
                status: .idle,
                lastResult: facets.lastResult,
                isStale: facets.lastResult != nil
            )
        }
    }

    // MARK: - Navigation & Isolated Direct Trace-ID Lookup

    /// Opens the existing Trace Detail route for `traceID` using the active ``timeRange`` without
    /// mutating ``filter`` or loaded summaries.
    public func openTrace(traceID: String, using router: AppRouter) {
        let trimmed = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return
        }
        router.openTrace(traceID: trimmed, timeRange: filter.timeRange)
    }

    /// Validates a direct trace-ID string fail-closed before routing.
    public static func validateDirectTraceID(_ raw: String) -> TraceDirectLookupValidation {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return .invalid(message: "Enter a trace ID to open.")
        }
        if trimmed.rangeOfCharacter(from: .whitespacesAndNewlines) != nil {
            return .invalid(message: "Trace IDs cannot contain spaces.")
        }
        if trimmed.contains("/") || trimmed.contains("?") || trimmed.contains("#") {
            return .invalid(message: "Trace ID contains unsupported characters.")
        }
        return .valid
    }

    /// Validates ``directTraceIDInput`` and navigates to the trace detail waterfall without
    /// modifying active list filters, search text, results, or cache identity.
    @discardableResult
    public func openDirectTraceID(using router: AppRouter) -> Bool {
        let validation = Self.validateDirectTraceID(directTraceIDInput)
        directTraceIDValidation = validation
        guard validation == .valid else {
            return false
        }
        let target = directTraceIDInput.trimmingCharacters(in: .whitespacesAndNewlines)
        router.openTrace(traceID: target, timeRange: filter.timeRange)
        return true
    }

    /// Resets the isolated direct-lookup draft and clears any validation error.
    public func resetDirectTraceIDLookup() {
        directTraceIDInput = ""
        directTraceIDValidation = .valid
    }

    /// Clears any stale direct-lookup validation message as the user edits the ID field.
    public func updateDirectTraceIDInput(_ newValue: String) {
        directTraceIDInput = newValue
        if directTraceIDValidation.isInvalid {
            directTraceIDValidation = .valid
        }
    }

    internal static func classifyNonCancelledError(_ rawError: any Error) -> ObserveError? {
        if rawError is CancellationError {
            return nil
        }
        let observeError =
            (rawError as? ObserveError)
            ?? .transport(message: rawError.localizedDescription)
        return observeError == .cancelled ? nil : observeError
    }

    internal static func isUnsupportedEndpointError(_ error: ObserveError) -> Bool {
        switch error {
        case .notFound:
            return true
        case .badRequest(let statusCode, _):
            return statusCode == 405
        case .serverError(let statusCode, _):
            return statusCode == 501
        default:
            return false
        }
    }
}
