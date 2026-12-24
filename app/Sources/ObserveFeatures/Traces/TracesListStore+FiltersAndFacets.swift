// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TracesListStore {
    // MARK: - Search Debouncing & Submission

    /// Updates the transaction-name search text and schedules a debounced server reload.
    ///
    /// Cancels any earlier pending search debounce so rapid typing triggers at most one reload for
    /// the final normalized query text.
    public func updateSearchText(_ newValue: String) {
        searchText = newValue
        searchDebounceGeneration &+= 1
        let generation = searchDebounceGeneration
        activeSearchDebounceTask?.cancel()
        activeSearchDebounceTask = nil

        let trimmed = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
        let debounceDuration = searchDebounceDuration

        activeSearchDebounceTask = Task { [weak self] in
            if debounceDuration > .zero {
                do {
                    try await self?.sleep(debounceDuration)
                } catch {
                    return
                }
            }
            guard let self, !Task.isCancelled, generation == self.searchDebounceGeneration else {
                return
            }
            self.activeSearchDebounceTask = nil
            await self.commitNormalizedQueryText(trimmed)
        }
    }

    /// Immediately executes the current ``searchText`` query without waiting for the debounce timer.
    public func submitSearchNow() async {
        cancelSearchDebounceOnly()
        let trimmed = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        await commitNormalizedQueryText(trimmed)
    }

    /// Clears the transaction-name search query immediately.
    public func clearSearch() async {
        cancelSearchDebounceOnly()
        searchText = ""
        await commitNormalizedQueryText("")
    }

    /// Awaits any in-flight search debounce task (useful for deterministic testing).
    public func waitForPendingSearch() async {
        await activeSearchDebounceTask?.value
    }

    // MARK: - Atomic Filter Mutations & Draft Apply

    /// Validates and atomically commits a draft ``TraceFilterState`` from the filter editor sheet.
    ///
    /// Invalid drafts return field-level errors without mutating active state or issuing network
    /// calls. Reapplying an equivalent normalized snapshot is a no-op. Valid changes execute
    /// exactly one first-page reload and one contextual facet refresh.
    @discardableResult
    public func applyDraft(_ draft: TraceFilterState) async -> TraceFilterValidation {
        let validation = draft.validate()
        guard validation.isValid else {
            return validation
        }

        var candidate = draft.normalized()
        // Global time range remains authoritative even if changed while the sheet was open.
        candidate.timeRange = filter.timeRange
        await commitFilterSnapshot(candidate)
        return .valid
    }

    /// Atomically clears every active filter while preserving the global ``timeRange``.
    public func clearFilters() async {
        cancelSearchDebounceOnly()
        let cleared = filter.clearingFiltersPreservingTimeRange()
        searchText = ""
        await commitFilterSnapshot(cleared)
    }

    public func selectProject(_ project: String?) async {
        var updated = filter
        updated.project = project
        updated.queryText = searchText
        await commitFilterSnapshot(updated)
    }

    /// Toggles `errorsOnly` atomically.
    public func toggleErrorsOnly() async {
        var updated = filter
        updated.errorsOnly.toggle()
        await commitFilterSnapshot(updated)
    }

    /// Removes the `errorsOnly` filter atomically.
    public func removeErrorsOnlyFilter() async {
        guard filter.errorsOnly else {
            return
        }
        var updated = filter
        updated.errorsOnly = false
        await commitFilterSnapshot(updated)
    }

    /// Removes both minimum and maximum duration bounds atomically.
    public func removeDurationFilter() async {
        guard filter.minimumDurationMilliseconds != nil || filter.maximumDurationMilliseconds != nil else {
            return
        }
        var updated = filter
        updated.minimumDurationMilliseconds = nil
        updated.maximumDurationMilliseconds = nil
        await commitFilterSnapshot(updated)
    }

    /// Removes one service filter value atomically.
    public func removeServiceFilter(_ service: String) async {
        var updated = filter
        updated.services.removeAll { $0 == service }
        await commitFilterSnapshot(updated)
    }

    /// Removes the environment filter atomically.
    public func removeEnvironmentFilter() async {
        guard filter.environment != nil else {
            return
        }
        var updated = filter
        updated.environment = nil
        await commitFilterSnapshot(updated)
    }

    /// Removes one operation filter value atomically.
    public func removeOperationFilter(_ operation: String) async {
        var updated = filter
        updated.operations.removeAll { $0 == operation }
        await commitFilterSnapshot(updated)
    }

    /// Removes the release filter atomically.
    public func removeReleaseFilter() async {
        guard filter.release != nil else {
            return
        }
        var updated = filter
        updated.release = nil
        await commitFilterSnapshot(updated)
    }

    /// Removes the server identifier filter atomically.
    public func removeServerFilter() async {
        guard filter.serverID != nil else {
            return
        }
        var updated = filter
        updated.serverID = nil
        await commitFilterSnapshot(updated)
    }

    /// Removes one exact transaction tag predicate atomically.
    public func removeTagFilter(_ tag: TraceTagPredicate) async {
        var updated = filter
        updated.tags.removeAll { $0 == tag }
        await commitFilterSnapshot(updated)
    }

    // MARK: - Global Scope Changes (Time Range & Server Switching)

    /// Updates the authoritative global ``timeRange`` and reloads results and facets once.
    public func updateTimeRange(_ newTimeRange: TimeRange) async {
        guard newTimeRange != filter.timeRange else {
            return
        }
        reconcilePendingSearchTextIntoFilter()
        filter.timeRange = newTimeRange
        await reloadResultsAndFacets(preserveLoadedState: false)
    }

    /// Switches to a new enrolled server profile, cancelling prior work, resetting transient
    /// execution state, and reloading results and facets once.
    public func switchServer(
        serverID: String,
        serverURL: URL?,
        traceService: any TraceService
    ) async {
        guard serverID != self.serverID || serverURL != self.serverURL else {
            return
        }
        cancelPendingWork()
        reconcilePendingSearchTextIntoFilter()
        self.serverID = serverID
        self.serverURL = serverURL
        self.traceService = traceService
        self.summaries = []
        self.listCoverage = nil
        self.nextCursor = nil
        self.hasMore = false
        self.seenCursors = []
        self.activeWindowTimeRange = nil
        self.paginationState = .idle
        self.refreshError = nil
        self.unsupportedServerMessage = nil
        self.facets = TraceFacetDiscoveryState()
        self.state = .idle
        await reloadResultsAndFacets(preserveLoadedState: false)
    }

    // MARK: - Facet Retry & State Handlers

    /// Retries contextual trace facet discovery without clearing loaded trace summaries.
    public func retryFacets() async {
        activeFacetsTask?.cancel()
        activeFacetsTask = nil

        facetsGeneration &+= 1
        let generation = facetsGeneration

        facets = TraceFacetDiscoveryState(
            status: .loading,
            lastResult: facets.lastResult,
            isStale: facets.lastResult != nil
        )

        let query = executionFilter().toFacetQuery(allowPartial: true)
        let service = traceService

        let task = Task { [weak self] in
            do {
                let result = try await service.fetchTraceFacets(query)
                guard !Task.isCancelled else {
                    return
                }
                self?.applyLoadedFacets(result, generation: generation)
            } catch {
                self?.handleFacetFailure(error, generation: generation)
            }
        }

        activeFacetsTask = task
        await task.value
        if generation == facetsGeneration {
            activeFacetsTask = nil
        }
    }

    /// Dismisses the non-destructive pull-to-refresh error banner while preserving loaded results.
    public func dismissRefreshError() {
        refreshError = nil
    }

    internal func applyLoadedFacets(_ result: TraceFacetsResult, generation: UInt64) {
        guard generation == facetsGeneration else {
            return
        }
        facets = TraceFacetDiscoveryState(
            status: .loaded,
            lastResult: result,
            isStale: false
        )
    }

    internal func handleFacetFailure(_ rawError: any Error, generation: UInt64) {
        guard !Task.isCancelled, generation == facetsGeneration else {
            return
        }
        guard let observeError = Self.classifyNonCancelledError(rawError) else {
            if facets.status == .loading {
                facets = TraceFacetDiscoveryState(
                    status: .idle,
                    lastResult: facets.lastResult,
                    isStale: facets.lastResult != nil
                )
            }
            return
        }

        if Self.isUnsupportedEndpointError(observeError) {
            facets = TraceFacetDiscoveryState(
                status: .unsupportedServer(message: Self.unsupportedFacetsMessage),
                lastResult: nil,
                isStale: false
            )
            return
        }

        facets = TraceFacetDiscoveryState(
            status: .failed(observeError),
            lastResult: facets.lastResult,
            isStale: facets.lastResult != nil
        )
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    internal func cancelSearchDebounceOnly() {
        searchDebounceGeneration &+= 1
        activeSearchDebounceTask?.cancel()
        activeSearchDebounceTask = nil
    }

    internal func reconcilePendingSearchTextIntoFilter() {
        cancelSearchDebounceOnly()
        let trimmed = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        filter.queryText = trimmed
        searchText = trimmed
    }

    private func commitNormalizedQueryText(_ trimmed: String) async {
        var updated = filter
        updated.queryText = trimmed
        await commitFilterSnapshot(updated, syncSearchText: false)
    }

    private func commitFilterSnapshot(
        _ candidate: TraceFilterState,
        syncSearchText: Bool = true
    ) async {
        let normalized = candidate.normalized()
        guard normalized != filter.normalized() else {
            if syncSearchText && searchText != normalized.queryText {
                searchText = normalized.queryText
            }
            return
        }
        cancelSearchDebounceOnly()
        filter = normalized
        if syncSearchText {
            searchText = normalized.queryText
        }
        await reloadResultsAndFacets(preserveLoadedState: false)
    }
}
