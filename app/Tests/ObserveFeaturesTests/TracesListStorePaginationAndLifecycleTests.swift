// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("TracesListStore Pagination, Generations, and Lifecycle")
@MainActor
struct TracesListStoreLifecycleTests {
    private nonisolated static let baseDate = Date(timeIntervalSince1970: 1_765_207_500)

    @Test("Pagination deduplicates appended traces, blocks concurrent loads, and stops on repeated cursor")
    func paginationLifecycleAndFailClosedCursors() async throws {
        let traceA = makeSummary(id: "trace-a", name: "POST /a")
        let traceB = makeSummary(id: "trace-b", name: "POST /b")
        let traceC = makeSummary(id: "trace-c", name: "POST /c")

        let fakeService = FakeTraceService()
        let page2Gate = FakeSuspensionGate()
        let callCounter = LockedCounter()
        fakeService.setTracesHandler { query in
            let count = callCounter.increment()
            if query.cursor == nil {
                return TracePage(traces: [traceA, traceB], nextCursor: "cur-2", hasMore: true)
            }
            if query.cursor == "cur-2" {
                if count == 2 {
                    try await page2Gate.wait()
                    throw ObserveError.unreachable(message: "Transient network error")
                }
                return TracePage(traces: [traceB, traceC], nextCursor: "cur-3", hasMore: true)
            }
            if query.cursor == "cur-3" {
                return TracePage(traces: [], nextCursor: "cur-2", hasMore: true)
            }
            return TracePage(traces: [], nextCursor: nil, hasMore: false)
        }

        let store = TracesListStore(traceService: fakeService, timeRange: .last1Hour, limit: 2)
        await store.load()
        #expect(store.summaries.map(\.traceID) == ["trace-a", "trace-b"])
        #expect(store.shouldLoadMore(for: "trace-b", threshold: 1) == true)
        #expect(store.shouldLoadMore(for: "trace-a", threshold: 1) == false)

        let firstLoadMore = Task { await store.loadNextPage() }
        await page2Gate.waitUntilArrivals(atLeast: 1)
        await store.loadNextPage()
        page2Gate.open()
        await firstLoadMore.value

        #expect(fakeService.fetchTracesCallCount == 2)
        #expect(store.paginationState.error != nil)

        await store.retryNextPage()
        #expect(fakeService.fetchTracesCallCount == 3)
        #expect(store.summaries.map(\.traceID) == ["trace-a", "trace-b", "trace-c"])
        #expect(store.nextCursor == "cur-3")

        await store.loadNextPage()
        #expect(fakeService.fetchTracesCallCount == 4)
        #expect(store.hasMore == false)
        #expect(store.nextCursor == nil)
        #expect(store.paginationState.error != nil)
    }

    @Test("Refresh failure preserves last-good rows and exposes dismissible refresh error")
    func refreshFailurePreservesRows() async throws {
        let initial = makeSummary(id: "trace-initial", name: "GET /initial")
        let fakeService = FakeTraceService(
            tracesResponse: .success(TracePage(traces: [initial], nextCursor: nil, hasMore: false))
        )
        let store = TracesListStore(traceService: fakeService, timeRange: .last1Hour)
        await store.load()
        #expect(store.summaries == [initial])

        fakeService.setTracesResponse(.failure(.unreachable(message: "Offline")))
        await store.refresh()
        #expect(fakeService.invalidateTraceListCachesCallCount == 1)
        #expect(store.summaries == [initial])
        #expect(store.refreshError == .unreachable(message: "Offline"))

        store.dismissRefreshError()
        #expect(store.refreshError == nil)
    }

    @Test("Stale first-page and facet generations are discarded independently")
    func staleGenerationsAreDiscarded() async throws {
        let staleSummary = makeSummary(id: "trace-stale", name: "GET /stale")
        let freshSummary = makeSummary(id: "trace-fresh", name: "GET /fresh")
        let staleResultsGate = FakeSuspensionGate()
        let staleFacetsGate = FakeSuspensionGate()
        let fakeService = FakeTraceService()
        fakeService.setTracesHandler { query in
            if query.queryText == "slow" {
                try await staleResultsGate.wait()
                return TracePage(traces: [staleSummary], nextCursor: nil, hasMore: false)
            }
            return TracePage(traces: [freshSummary], nextCursor: nil, hasMore: false)
        }
        fakeService.setTraceFacetsHandler { query in
            if query.queryText == "slow" {
                try await staleFacetsGate.wait()
                return Self.makeFacetResult(matchingTraces: 999)
            }
            return Self.makeFacetResult(matchingTraces: 1)
        }

        let store = TracesListStore(traceService: fakeService, timeRange: .last1Hour, searchDebounceDuration: .zero)
        let slowTask = Task {
            await store.applyDraft(TraceFilterState(timeRange: .last1Hour, queryText: "slow"))
        }
        await staleResultsGate.waitUntilArrivals(atLeast: 1)
        await staleFacetsGate.waitUntilArrivals(atLeast: 1)
        await store.applyDraft(TraceFilterState(timeRange: .last1Hour, queryText: "fresh"))
        staleResultsGate.open()
        staleFacetsGate.open()
        await slowTask.value

        #expect(store.summaries == [freshSummary])
        #expect(store.facets.matchingTracesCount == 1)
    }

    @Test("Unsupported server surfaces upgrade guidance without falling back to transactions")
    func unsupportedServerNeverFallsBack() async {
        let unsupportedService = FakeTraceService.failing(with: .notFound(message: "404 Not Found"))
        let store = TracesListStore(traceService: unsupportedService, timeRange: .last1Hour)
        await store.load()
        #expect(store.isUnsupportedServer == true)
        #expect(unsupportedService.fetchTransactionsCallCount == 0)
        #expect(store.facets.status.isUnsupportedServer == true)
    }

    @Test("Facet failure preserves results, direct lookup stays isolated, and server switch resets state")
    func facetRecoveryDirectLookupAndServerSwitch() async throws {
        let summary = makeSummary(id: "trace-ok", name: "POST /pay")
        let partialService = FakeTraceService(
            tracesResponse: .success(TracePage(traces: [summary], nextCursor: nil, hasMore: false)),
            traceFacetsResponse: .failure(.serverError(statusCode: 500, message: "Facets busy"))
        )
        var reenrollErrors: [ObserveError] = []
        let store = TracesListStore(
            traceService: partialService,
            timeRange: .last1Hour,
            serverID: "srv-1",
            serverURL: URL(string: "https://one.observe.local"),
            onReenrollmentRequired: { error in reenrollErrors.append(error) }
        )
        await store.load()
        #expect(store.summaries == [summary])
        #expect(store.facets.status.error != nil)

        partialService.setTraceFacetsResponse(.success(try ObserveContractFixtures.populatedTraceFacets()))
        await store.retryFacets()
        #expect(store.facets.status == .loaded)

        let router = AppRouter(selectedTab: .traces)
        store.directTraceIDInput = "bad trace/id"
        #expect(store.openDirectTraceID(using: router) == false)
        #expect(store.directTraceIDValidation.isInvalid == true)

        store.updateDirectTraceIDInput("4f2a91be00112233")
        #expect(store.openDirectTraceID(using: router) == true)
        #expect(router.tracesPath.last == .traceDetail(traceID: "4f2a91be00112233", timeRange: .last1Hour))
        #expect(store.summaries == [summary])

        let revokedService = FakeTraceService.failing(with: .unauthorized(statusCode: 401, message: "revoked"))
        await store.switchServer(
            serverID: "srv-2",
            serverURL: URL(string: "https://two.observe.local"),
            traceService: revokedService
        )
        #expect(store.serverID == "srv-2")
        #expect(store.summaries.isEmpty)
        #expect(revokedService.fetchTracesCallCount == 1)
        #expect(reenrollErrors.first?.requiresReenrollment == true)
    }

    private func makeSummary(id: String, name: String) -> TraceSummary {
        TraceSummary(
            traceID: id,
            projectID: "1",
            name: name,
            startedAt: Self.baseDate.addingTimeInterval(-1),
            lastActivityAt: Self.baseDate,
            durationMilliseconds: 420,
            services: ["checkout-api"],
            spanCount: 5,
            transactionCount: 2,
            errorCount: 0
        )
    }

    private nonisolated static func makeFacetResult(matchingTraces: Int64) -> TraceFacetsResult {
        TraceFacetsResult(
            from: baseDate.addingTimeInterval(-3_600),
            to: baseDate,
            matchingTraces: matchingTraces,
            fields: [],
            fieldsTruncated: false
        )
    }
}

extension TracesListStoreLifecycleTests {
    @Test("Relative time range is pinned across first page, facets, and continuations even as clock advances")
    func relativeWindowPinnedAcrossPagination() async throws {
        let clock = LockedClock(Self.baseDate)
        let traceA = makeSummary(id: "trace-a", name: "POST /a")
        let traceB = makeSummary(id: "trace-b", name: "POST /b")
        let fakeService = FakeTraceService()
        fakeService.setTracesHandler { query in
            if query.cursor == nil {
                return TracePage(traces: [traceA], nextCursor: "cur-2", hasMore: true)
            }
            return TracePage(traces: [traceB], nextCursor: nil, hasMore: false)
        }

        let store = TracesListStore(
            traceService: fakeService,
            timeRange: .last1Hour,
            limit: 1,
            now: { clock.current }
        )
        await store.load()
        let expectedWindow = TimeRange.absolute(
            from: Self.baseDate.addingTimeInterval(-3_600),
            to: Self.baseDate
        )
        #expect(fakeService.recordedTraceQueries.first?.timeRange == expectedWindow)
        #expect(fakeService.recordedTraceFacetQueries.first?.timeRange == expectedWindow)

        clock.advance(by: 300)
        await store.loadNextPage()
        #expect(fakeService.recordedTraceQueries.last?.timeRange == expectedWindow)
        #expect(store.summaries.map(\.traceID) == ["trace-a", "trace-b"])
    }

    @Test("Cancelled facet discovery resumes automatically when loadIfNeeded runs on a loaded list")
    func cancelledFacetsResumeOnLoadIfNeeded() async throws {
        let facetsGate = FakeSuspensionGate()
        let summary = makeSummary(id: "trace-1", name: "GET /health")
        let fakeService = FakeTraceService(
            tracesResponse: .success(TracePage(traces: [summary], nextCursor: nil, hasMore: false))
        )
        fakeService.setTraceFacetsHandler { _ in
            try await facetsGate.wait()
            return Self.makeFacetResult(matchingTraces: 1)
        }

        let store = TracesListStore(traceService: fakeService, timeRange: .last1Hour)
        let initialLoad = Task { await store.load() }
        await facetsGate.waitUntilArrivals(atLeast: 1)
        #expect(store.state.isLoaded)

        store.cancelPendingWork()
        await initialLoad.value
        #expect(store.state.isLoaded)
        #expect(store.facets.status == .idle)

        facetsGate.open()
        await store.loadIfNeeded()
        #expect(fakeService.fetchTracesCallCount == 1)
        #expect(fakeService.fetchTraceFacetsCallCount == 2)
        #expect(store.facets.status == .loaded)
    }
}

private final class LockedClock: @unchecked Sendable {
    private let lock = NSLock()
    private var date: Date

    init(_ initial: Date) {
        self.date = initial
    }

    var current: Date {
        lock.lock()
        defer { lock.unlock() }
        return date
    }

    func advance(by interval: TimeInterval) {
        lock.lock()
        defer { lock.unlock() }
        date = date.addingTimeInterval(interval)
    }
}

private final class LockedCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0

    func increment() -> Int {
        lock.lock()
        defer { lock.unlock() }
        count += 1
        return count
    }
}
