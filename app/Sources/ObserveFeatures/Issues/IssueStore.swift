// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store owning the Issues list screen: status segmentation, debounced
/// search with in-flight request cancellation, level/service/time-window filtering, scroll
/// pagination, visible-row-only 24-hour sparkline loading, and optimistic swipe status mutations
/// with undo and exact-position rollback on failure.
@MainActor
@Observable
public final class IssueStore: IssueStatusMutator {
    public internal(set) var state: Loadable<[IssueGroup]> = .idle
    public internal(set) var query: IssueListQuery
    public internal(set) var searchText: String
    public internal(set) var isRefreshing: Bool = false
    public internal(set) var isLoadingMore: Bool = false
    public internal(set) var paginationError: ObserveError?
    public internal(set) var knownServices: [String] = []
    public internal(set) var sparklines: [String: IssueSparklineState] = [:]
    public internal(set) var undoBanner: IssueUndoBanner?
    public internal(set) var mutationErrorBanner: IssueMutationErrorBanner?
    public internal(set) var inFlightMutationGroupIDs: Set<String> = []
    public internal(set) var timeRangeExclusion: IssueTimeRangeExclusion = .empty

    public let serverURL: URL?

    @ObservationIgnored
    internal let issueService: any IssueService
    @ObservationIgnored
    internal let searchDebounceDuration: Duration
    @ObservationIgnored
    internal let debounceSleeper: @Sendable (Duration) async throws -> Void
    @ObservationIgnored
    internal let sparklineEventLimit: Int
    @ObservationIgnored
    internal let now: @Sendable () -> Date
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored
    internal var listRequestGeneration: UInt64 = 0
    @ObservationIgnored
    internal var searchDebounceTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activeListTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activePaginationTask: Task<Void, Never>?
    @ObservationIgnored
    internal var sparklineTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored
    internal var visibleGroupIDs: Set<String> = []

    @ObservationIgnored
    internal var inFlightMutations: [String: PendingStatusMutation] = [:]
    @ObservationIgnored
    internal var mutationTasks: [String: Task<Result<IssueGroup, ObserveError>, Never>] = [:]
    @ObservationIgnored
    internal var latestMutationToken: [String: UUID] = [:]
    @ObservationIgnored
    internal var activeUndoRecord: UndoStatusRecord?
    @ObservationIgnored
    internal var baselineGroupOrder: [String: Int] = [:]

    internal static let paginationPrefetchThreshold: Int = 3
    internal static let maxEmptyPageSkipAheadSteps: Int = 20

    public init(
        issueService: any IssueService,
        initialQuery: IssueListQuery = IssueListQuery(),
        serverURL: URL? = nil,
        searchDebounceDuration: Duration = .milliseconds(300),
        debounceSleeper: @escaping @Sendable (Duration) async throws -> Void = { duration in
            try await Task.sleep(for: duration)
        },
        sparklineEventLimit: Int = IssueSparklineBuilder.defaultEventLimit,
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.issueService = issueService
        self.query = initialQuery
        self.searchText = initialQuery.search
        self.serverURL = serverURL
        self.searchDebounceDuration = searchDebounceDuration
        self.debounceSleeper = debounceSleeper
        self.sparklineEventLimit = max(1, sparklineEventLimit)
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired

        if let initialService = initialQuery.normalizedService {
            self.knownServices = [initialService]
        }
    }

    /// Reference timestamp from the store's injectable clock for consistent relative formatting.
    public var currentDate: Date {
        now()
    }

    /// Loaded issue groups when ``state`` is `.loaded`, otherwise an empty array.
    public var issues: [IssueGroup] {
        state.value ?? []
    }

    /// Number of fetched issues excluded by the active ``TimeRange`` window.
    public var excludedByTimeRangeCount: Int {
        timeRangeExclusion.excludedCount
    }

    /// Whether additional issues beyond the fetched page may also fall outside the active window.
    public var hasMoreExcludedByTimeRange: Bool {
        timeRangeExclusion.hasMore
    }

    /// Structured empty-state presentation derived from the current query, pagination state, and
    /// count of fetched issues excluded by the active time window.
    public var emptyStatePresentation: IssueEmptyStatePresentation {
        IssueEmptyStatePresentation.resolve(
            query: query,
            timeRangeExclusion: timeRangeExclusion,
            isLoadingMore: isLoadingMore,
            referenceDate: now()
        )
    }

    /// Pushes ``IssuesRoute/issueDetail(groupID:timeRange:)`` carrying the store's active ``TimeRange``.
    public func selectIssue(_ issue: IssueGroup, using router: AppRouter) {
        router.openIssueDetail(groupID: issue.groupID, timeRange: query.timeRange)
    }

    /// Performs the initial load when ``state`` is `.idle`, or resumes work interrupted by tab
    /// disappearance (an orphaned `.loading` state or uncommitted debounced `searchText`).
    public func loadIfNeeded() async {
        let normalizedPendingSearch = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedCommittedSearch = query.normalizedSearch ?? ""
        let hasUncommittedSearch = normalizedPendingSearch != normalizedCommittedSearch && searchDebounceTask == nil
        let hasOrphanedLoadingState = state.isLoading && activeListTask == nil

        guard state.isIdle || hasOrphanedLoadingState || hasUncommittedSearch else {
            return
        }
        await loadIssues()
    }

    /// Reloads the first page for the current ``query``, cancelling any prior in-flight load.
    public func loadIssues() async {
        cancelSearchAndPaginationTasks()
        query.search = searchText
        query.offset = 0
        query.hasMore = false
        paginationError = nil
        await runListLoad(preserveLoadedState: false)
    }

    /// Invalidates the issue cache, reloads page 1 while keeping current content visible, and
    /// refreshes sparklines for currently visible rows only.
    public func refresh() async {
        cancelSearchAndPaginationTasks()
        cancelAllSparklineTasks()
        sparklines.removeAll()
        query.search = searchText
        query.offset = 0
        query.hasMore = false
        paginationError = nil
        isRefreshing = true
        await issueService.invalidateCache()
        await runListLoad(preserveLoadedState: state.isLoaded)
        isRefreshing = false
        reloadSparklinesForVisibleRows()
    }

    /// Retries loading the current query after a failure.
    public func retry() async {
        await loadIssues()
    }

    /// Cancels pending debounced search, list fetches, pagination, and sparkline fetches.
    public func cancelPendingWork() {
        listRequestGeneration &+= 1
        cancelSearchAndPaginationTasks()
        isRefreshing = false
        cancelAllSparklineTasks()
    }

    internal func cancelSearchAndPaginationTasks() {
        searchDebounceTask?.cancel()
        searchDebounceTask = nil
        activeListTask?.cancel()
        activeListTask = nil
        activePaginationTask?.cancel()
        activePaginationTask = nil
        isLoadingMore = false
    }

    internal func runListLoad(preserveLoadedState: Bool) async {
        activeListTask?.cancel()
        activeListTask = nil
        activePaginationTask?.cancel()
        activePaginationTask = nil
        isLoadingMore = false
        paginationError = nil

        listRequestGeneration &+= 1
        let generation = listRequestGeneration
        let snapshotQuery = query

        if !preserveLoadedState {
            resetTimeRangeExclusion()
            state = .loading
        }

        let task = Task { [weak self] in
            guard let self else {
                return
            }
            await self.fetchPagesAdvancingPastEmpty(
                startingFrom: snapshotQuery,
                generation: generation,
                isPagination: false
            )
        }
        activeListTask = task
        await task.value
        if generation == listRequestGeneration {
            activeListTask = nil
        }
    }

    internal func applyFetchedPage(
        rawIssues: [IssueGroup],
        evaluatedPage page: EvaluatedIssuePage,
        query fetchedQuery: IssueListQuery,
        hasMoreOverride: Bool? = nil,
        advanceOffset: Bool
    ) {
        recordKnownServices(from: rawIssues)
        baselineGroupOrder = Dictionary(
            uniqueKeysWithValues: page.items.enumerated().map { ($0.element.groupID, $0.offset) }
        )
        if advanceOffset {
            query.offset = fetchedQuery.offset
        }
        query.hasMore = hasMoreOverride ?? page.hasMore

        let visibleExcluded = applyInFlightMutations(to: page.excludedByTimeRange)
        timeRangeExclusion = IssueTimeRangeExclusion(
            excludedCount: min(visibleExcluded.count, fetchedQuery.targetItemCount),
            hasMore: !visibleExcluded.isEmpty && page.serverHasAdditionalRows,
            newestExcludedDate: visibleExcluded.map(\.lastSeen).max()
        )

        state = .loaded(applyInFlightMutations(to: page.items))
    }

    internal func resetTimeRangeExclusion() {
        timeRangeExclusion = .empty
    }

    internal func handleListFetchError(_ error: any Error, generation: UInt64, isPagination: Bool) {
        guard !Task.isCancelled, generation == listRequestGeneration else {
            return
        }
        let observeError = ServiceIssueStatusMutator.classifyError(error)
        guard observeError != .cancelled else {
            return
        }
        if isPagination {
            paginationError = observeError
        } else {
            resetTimeRangeExclusion()
            state = .failed(observeError)
        }
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    internal func recordKnownServices(_ services: [String]) {
        guard !services.isEmpty else {
            return
        }
        var combined = Set(knownServices)
        var changed = false
        for service in services where combined.insert(service).inserted {
            changed = true
        }
        if changed {
            knownServices = combined.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }
        }
    }

    private func recordKnownServices(from issues: [IssueGroup]) {
        let extracted = issues.compactMap { issue -> String? in
            guard let trimmed = issue.service?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
                return nil
            }
            return trimmed
        }
        recordKnownServices(extracted)
    }
}

internal struct EvaluatedIssuePage: Sendable {
    let items: [IssueGroup]
    let hasMore: Bool
    let excludedByTimeRange: [IssueGroup]
    let serverHasAdditionalRows: Bool

    static func evaluate(
        rawIssues: [IssueGroup],
        targetCount: Int,
        timeRange: TimeRange,
        referenceDate: Date
    ) -> EvaluatedIssuePage {
        let deduplicated = deduplicatePreservingOrder(rawIssues)
        let window = timeRange.queryParameters(now: referenceDate)

        var filtered: [IssueGroup] = []
        var excluded: [IssueGroup] = []
        filtered.reserveCapacity(deduplicated.count)

        for issue in deduplicated {
            let matches: Bool
            switch timeRange {
            case .relative:
                matches = issue.lastSeen >= window.from
            case .absolute:
                matches = issue.lastSeen >= window.from && issue.lastSeen <= window.to
            }
            if matches {
                filtered.append(issue)
            } else {
                excluded.append(issue)
            }
        }

        let hasMore = computeHasMore(
            filteredCount: filtered.count,
            deduplicated: deduplicated,
            targetCount: targetCount,
            windowFrom: window.from
        )
        return EvaluatedIssuePage(
            items: Array(filtered.prefix(targetCount)),
            hasMore: hasMore,
            excludedByTimeRange: excluded,
            serverHasAdditionalRows: rawIssues.count > targetCount
        )
    }

    private static func computeHasMore(
        filteredCount: Int,
        deduplicated: [IssueGroup],
        targetCount: Int,
        windowFrom: Date
    ) -> Bool {
        if filteredCount > targetCount {
            return true
        }
        guard deduplicated.count > targetCount, let oldestFetched = deduplicated.last else {
            return false
        }
        return oldestFetched.lastSeen >= windowFrom
    }

    private static func deduplicatePreservingOrder(_ issues: [IssueGroup]) -> [IssueGroup] {
        var seen: Set<String> = []
        var unique: [IssueGroup] = []
        unique.reserveCapacity(issues.count)
        for issue in issues where seen.insert(issue.groupID).inserted {
            unique.append(issue)
        }
        return unique
    }
}

internal struct PendingStatusMutation: Sendable {
    let token: UUID
    let targetStatus: IssueStatus
}

internal struct RowAnchor: Sendable {
    let originalIndex: Int
    let predecessorGroupID: String?
    let successorGroupID: String?
}

internal struct UndoStatusRecord: Sendable {
    let id: UUID
    let originalIssue: IssueGroup
    let anchor: RowAnchor
    let previousStatus: IssueStatus
    let appliedStatus: IssueStatus
}
