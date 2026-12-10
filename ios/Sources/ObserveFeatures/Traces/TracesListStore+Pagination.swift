// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TracesListStore {
    /// Appends the next page of trace summaries using ``nextCursor``.
    ///
    /// Ignores concurrent triggers while a first-page or pagination request is active, deduplicates
    /// appended summaries by `traceID`, and fails closed if the server returns a missing or
    /// repeated cursor while reporting `hasMore == true`.
    public func loadNextPage() async {
        guard canStartPagination else {
            return
        }
        guard let cursor = validatedNextCursorForFetch() else {
            return
        }

        let generation = resultsGeneration
        let query = executionFilter().toSummaryQuery(project: project, limit: limit, cursor: cursor)
        let service = traceService
        paginationState = .loadingMore

        let task = Task { [weak self] in
            do {
                let page = try await service.fetchTraces(query)
                guard !Task.isCancelled else {
                    return
                }
                self?.applyAppendedPage(page, requestedCursor: cursor, generation: generation)
            } catch {
                self?.handlePaginationFailure(error, generation: generation)
            }
        }

        activePaginationTask = task
        await task.value
        if generation == resultsGeneration {
            activePaginationTask = nil
        }
    }

    /// Retries a failed pagination fetch using the preserved ``nextCursor``.
    public func retryNextPage() async {
        guard case .failed = paginationState, hasMore, nextCursor != nil else {
            return
        }
        paginationState = .idle
        await loadNextPage()
    }

    internal func reloadResultsAndFacets(preserveLoadedState: Bool) async {
        let executionWindow = pinnedExecutionTimeRange(for: filter.timeRange)
        prepareForReload(preserveLoadedState: preserveLoadedState, executionWindow: executionWindow)

        let currentResultsGeneration = resultsGeneration
        let currentFacetsGeneration = facetsGeneration
        let resultsTask = startFirstPageTask(
            executionWindow: executionWindow,
            preserveLoadedState: preserveLoadedState,
            generation: currentResultsGeneration
        )
        let facetsTask = startFacetsTask(
            executionWindow: executionWindow,
            generation: currentFacetsGeneration
        )

        activeResultsTask = resultsTask
        activeFacetsTask = facetsTask

        await resultsTask.value
        if currentResultsGeneration == resultsGeneration {
            activeResultsTask = nil
            if isRefreshing {
                isRefreshing = false
            }
        }

        await facetsTask.value
        if currentFacetsGeneration == facetsGeneration {
            activeFacetsTask = nil
        }
    }

    private var canStartPagination: Bool {
        hasMore
            && paginationState != .loadingMore
            && activeResultsTask == nil
            && activePaginationTask == nil
    }

    private func validatedNextCursorForFetch() -> String? {
        guard let cursor = nextCursor, !cursor.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            failClosedPagination(reason: "has_more is true without next_cursor")
            return nil
        }
        guard !seenCursors.contains(cursor) else {
            failClosedPagination(reason: "server repeated pagination cursor '\(cursor)'")
            return nil
        }
        return cursor
    }

    private func prepareForReload(preserveLoadedState: Bool, executionWindow: TimeRange) {
        activeResultsTask?.cancel()
        activeResultsTask = nil
        activePaginationTask?.cancel()
        activePaginationTask = nil
        activeFacetsTask?.cancel()
        activeFacetsTask = nil

        resultsGeneration &+= 1
        facetsGeneration &+= 1
        refreshError = nil

        if !preserveLoadedState {
            activeWindowTimeRange = executionWindow
            summaries = []
            nextCursor = nil
            hasMore = false
            seenCursors = []
            paginationState = .idle
            unsupportedServerMessage = nil
            state = .loading
        }

        facets = TraceFacetDiscoveryState(
            status: .loading,
            lastResult: facets.lastResult,
            isStale: facets.lastResult != nil
        )
    }

    private func startFirstPageTask(
        executionWindow: TimeRange,
        preserveLoadedState: Bool,
        generation: UInt64
    ) -> Task<Void, Never> {
        let query = executionFilter(using: executionWindow).toSummaryQuery(
            project: project,
            limit: limit,
            cursor: nil
        )
        let service = traceService
        return Task { [weak self] in
            do {
                let page = try await service.fetchTraces(query)
                guard !Task.isCancelled else {
                    return
                }
                self?.applyFirstPage(page, executionWindow: executionWindow, generation: generation)
            } catch {
                self?.handleFirstPageFailure(
                    error,
                    preserveLoadedState: preserveLoadedState,
                    generation: generation
                )
            }
        }
    }

    private func startFacetsTask(
        executionWindow: TimeRange,
        generation: UInt64
    ) -> Task<Void, Never> {
        let query = executionFilter(using: executionWindow).toFacetQuery(project: project)
        let service = traceService
        return Task { [weak self] in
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
    }

    private func applyFirstPage(
        _ page: TracePage,
        executionWindow: TimeRange,
        generation: UInt64
    ) {
        guard generation == resultsGeneration else {
            return
        }

        let deduplicated = Self.deduplicate(page.traces, existingIDs: [])
        activeWindowTimeRange = executionWindow
        summaries = deduplicated
        state = .loaded(deduplicated)
        seenCursors = []
        refreshError = nil
        unsupportedServerMessage = nil

        guard page.hasMore else {
            nextCursor = nil
            hasMore = false
            paginationState = .idle
            return
        }

        if let cursor = Self.nonEmptyCursor(page.nextCursor) {
            nextCursor = cursor
            hasMore = true
            paginationState = .idle
        } else {
            failClosedPagination(reason: "has_more is true without next_cursor")
        }
    }

    private func applyAppendedPage(
        _ page: TracePage,
        requestedCursor: String,
        generation: UInt64
    ) {
        guard generation == resultsGeneration else {
            return
        }

        var updatedSeenCursors = seenCursors
        updatedSeenCursors.insert(requestedCursor)

        if page.hasMore {
            guard let nextCursorValue = Self.nonEmptyCursor(page.nextCursor) else {
                seenCursors = updatedSeenCursors
                failClosedPagination(reason: "has_more is true without next_cursor")
                return
            }
            guard !updatedSeenCursors.contains(nextCursorValue) else {
                seenCursors = updatedSeenCursors
                failClosedPagination(reason: "server repeated pagination cursor '\(nextCursorValue)'")
                return
            }
            commitAppendedTraces(
                page.traces,
                seenCursors: updatedSeenCursors,
                nextCursor: nextCursorValue,
                hasMore: true
            )
        } else {
            commitAppendedTraces(
                page.traces,
                seenCursors: updatedSeenCursors,
                nextCursor: nil,
                hasMore: false
            )
        }
    }

    private func commitAppendedTraces(
        _ incoming: [TraceSummary],
        seenCursors updatedSeenCursors: Set<String>,
        nextCursor nextCursorValue: String?,
        hasMore moreAvailable: Bool
    ) {
        let existingIDs = Set(summaries.map(\.traceID))
        let appended = Self.deduplicate(incoming, existingIDs: existingIDs)
        summaries.append(contentsOf: appended)
        state = .loaded(summaries)
        seenCursors = updatedSeenCursors
        nextCursor = nextCursorValue
        hasMore = moreAvailable
        paginationState = .idle
    }

    private func failClosedPagination(reason: String) {
        hasMore = false
        nextCursor = nil
        paginationState = .failed(
            .mappingFailed(type: "TracePage", field: "next_cursor", reason: reason)
        )
    }

    private func handleFirstPageFailure(
        _ rawError: any Error,
        preserveLoadedState: Bool,
        generation: UInt64
    ) {
        guard !Task.isCancelled, generation == resultsGeneration else {
            return
        }
        guard let observeError = Self.classifyNonCancelledError(rawError) else {
            return
        }

        if Self.isUnsupportedEndpointError(observeError) {
            if preserveLoadedState && !summaries.isEmpty {
                refreshError = observeError
            } else {
                unsupportedServerMessage = Self.unsupportedTracesMessage
                state = .failed(observeError)
            }
            return
        }

        if preserveLoadedState && !summaries.isEmpty {
            refreshError = observeError
        } else {
            unsupportedServerMessage = nil
            state = .failed(observeError)
        }

        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    private func handlePaginationFailure(_ rawError: any Error, generation: UInt64) {
        guard !Task.isCancelled, generation == resultsGeneration else {
            return
        }
        guard let observeError = Self.classifyNonCancelledError(rawError) else {
            if paginationState == .loadingMore {
                paginationState = .idle
            }
            return
        }
        paginationState = .failed(observeError)
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    internal func executionFilter(using overrideWindow: TimeRange? = nil) -> TraceFilterState {
        var resolved = filter
        resolved.timeRange = overrideWindow ?? activeWindowTimeRange ?? pinnedExecutionTimeRange(for: filter.timeRange)
        return resolved
    }

    internal func pinnedExecutionTimeRange(for timeRange: TimeRange) -> TimeRange {
        switch timeRange {
        case .absolute:
            return timeRange
        default:
            let window = timeRange.queryParameters(now: now())
            return .absolute(from: window.from, to: window.to)
        }
    }

    internal static func nonEmptyCursor(_ raw: String?) -> String? {
        guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return nil
        }
        return raw
    }

    internal static func deduplicate(
        _ incoming: [TraceSummary],
        existingIDs: Set<String>
    ) -> [TraceSummary] {
        var seen = existingIDs
        var result: [TraceSummary] = []
        result.reserveCapacity(incoming.count)
        for summary in incoming where seen.insert(summary.traceID).inserted {
            result.append(summary)
        }
        return result
    }

    internal static func classifyNonCancelledError(_ rawError: any Error) -> ObserveError? {
        if rawError is CancellationError {
            return nil
        }
        let observeError: ObserveError
        if let typed = rawError as? ObserveError {
            observeError = typed
        } else {
            observeError = .transport(message: rawError.localizedDescription)
        }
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
