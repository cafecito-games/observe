// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueStore {
    // MARK: - Filters & Debounced Search

    /// Switches the active project scope (`nil` clears the project filter) and reloads.
    public func selectProject(_ project: String?) async {
        let trimmed = project?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalized = (trimmed?.isEmpty == false) ? trimmed : nil
        guard query.normalizedProject != normalized || state.isIdle || state.isFailed else {
            return
        }
        query.project = normalized
        knownServices = query.normalizedService.map { [$0] } ?? []
        await loadIssues()
    }

    /// Switches the status segmented control (`unresolved`, `resolved`, `ignored`) and reloads.
    public func selectStatus(_ status: IssueStatus) async {
        guard query.status != status || state.isIdle || state.isFailed else {
            return
        }
        query.status = status
        await loadIssues()
    }

    /// Updates the severity level filter chip (`nil` clears the filter) and reloads.
    public func selectLevel(_ level: EventLevel?) async {
        guard query.level != level || state.isIdle || state.isFailed else {
            return
        }
        query.level = level
        await loadIssues()
    }

    /// Updates the service filter chip (`nil` clears the filter) and reloads.
    public func selectService(_ service: String?) async {
        let trimmed = service?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalized = (trimmed?.isEmpty == false) ? trimmed : nil
        guard query.normalizedService != normalized || state.isIdle || state.isFailed else {
            return
        }
        query.service = normalized
        if let normalized {
            recordKnownServices([normalized])
        }
        await loadIssues()
    }

    /// Updates the active time window filter chip and reloads.
    public func selectTimeRange(_ timeRange: TimeRange) async {
        guard query.timeRange != timeRange || state.isIdle || state.isFailed else {
            return
        }
        query.timeRange = timeRange
        await loadIssues()
    }

    /// Clears search text, level, and service filters and reloads the active status and window.
    public func clearFilters() async {
        searchText = ""
        query.search = ""
        query.level = nil
        query.service = nil
        await loadIssues()
    }

    /// Updates the search text with debouncing, cancelling any pending debounce timer and any
    /// currently in-flight list request so stale responses can never race into the list.
    public func updateSearch(_ newText: String) {
        let hadActiveListRequest = activeListTask != nil || state.isLoading
        searchText = newText

        cancelSearchAndPaginationTasks()
        paginationError = nil
        listRequestGeneration &+= 1

        let normalizedNew = newText.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedCurrent = query.normalizedSearch ?? ""
        if normalizedNew == normalizedCurrent && state.isLoaded && !hadActiveListRequest {
            query.search = newText
            return
        }

        scheduleDebouncedSearch(for: newText)
    }

    /// Immediately commits the current ``searchText`` without waiting for the debounce window.
    public func submitSearch() async {
        searchDebounceTask?.cancel()
        searchDebounceTask = nil
        query.search = searchText
        await loadIssues()
    }

    /// Clears ``searchText`` and immediately reloads without waiting for the debounce window.
    public func clearSearch() async {
        searchText = ""
        await submitSearch()
    }

    /// Awaits completion of any currently scheduled debounced search and its subsequent fetch.
    public func waitForPendingSearch() async {
        if let debounceTask = searchDebounceTask {
            await debounceTask.value
        }
        if let listTask = activeListTask {
            await listTask.value
        }
    }

    // MARK: - Pagination

    /// Triggers ``loadNextPage()`` when `currentIssueID` approaches the end of the loaded list.
    public func loadNextPageIfNeeded(currentIssueID: String) {
        guard
            query.hasMore,
            !isLoadingMore,
            activePaginationTask == nil,
            paginationError == nil,
            case .loaded(let loadedIssues) = state,
            let index = loadedIssues.firstIndex(where: { $0.groupID == currentIssueID })
        else {
            return
        }

        let triggerIndex = max(0, loadedIssues.count - Self.paginationPrefetchThreshold)
        guard index >= triggerIndex else {
            return
        }

        Task { [weak self] in
            await self?.loadNextPage()
        }
    }

    /// Loads the next page of issue groups while preventing duplicate concurrent page loads.
    public func loadNextPage() async {
        guard
            query.hasMore,
            !isLoadingMore,
            activePaginationTask == nil,
            activeListTask == nil,
            case .loaded = state
        else {
            return
        }

        isLoadingMore = true
        paginationError = nil
        let generation = listRequestGeneration
        let nextOffset = query.offset + query.limit
        var nextQuery = query
        nextQuery.offset = nextOffset

        let task = Task { [weak self] in
            guard let self else {
                return
            }
            await self.fetchPagesAdvancingPastEmpty(
                startingFrom: nextQuery,
                generation: generation,
                isPagination: true
            )
        }
        activePaginationTask = task
        await task.value
        if generation == listRequestGeneration {
            activePaginationTask = nil
            isLoadingMore = false
        }
    }

    internal func fetchPagesAdvancingPastEmpty(
        startingFrom initialQuery: IssueListQuery,
        generation: UInt64,
        isPagination: Bool
    ) async {
        var currentQuery = initialQuery
        var previousRawCount = -1

        for step in 0...Self.maxEmptyPageSkipAheadSteps {
            do {
                let rawIssues = try await issueService.fetchIssues(currentQuery.toIssueQuery())
                guard !Task.isCancelled, generation == listRequestGeneration else {
                    return
                }
                let page = EvaluatedIssuePage.evaluate(
                    rawIssues: rawIssues,
                    targetCount: currentQuery.targetItemCount,
                    timeRange: currentQuery.timeRange,
                    referenceDate: now()
                )
                let madeProgress = rawIssues.count > previousRawCount
                if page.items.isEmpty && page.hasMore && madeProgress && step < Self.maxEmptyPageSkipAheadSteps {
                    previousRawCount = rawIssues.count
                    currentQuery.offset += currentQuery.limit
                    continue
                }
                applyFetchedPage(
                    rawIssues: rawIssues,
                    evaluatedPage: page,
                    query: currentQuery,
                    hasMoreOverride: page.hasMore && madeProgress,
                    advanceOffset: isPagination || currentQuery.offset != initialQuery.offset
                )
                return
            } catch {
                handleListFetchError(error, generation: generation, isPagination: isPagination)
                return
            }
        }
    }

    private func scheduleDebouncedSearch(for newText: String) {
        let delay = searchDebounceDuration
        let sleeper = debounceSleeper
        searchDebounceTask = Task { [weak self] in
            do {
                if delay > .zero {
                    try await sleeper(delay)
                }
            } catch {
                return
            }
            guard !Task.isCancelled, let self else {
                return
            }
            self.searchDebounceTask = nil
            self.query.search = newText
            self.query.offset = 0
            self.query.hasMore = false
            await self.runListLoad(preserveLoadedState: false)
        }
    }
}
