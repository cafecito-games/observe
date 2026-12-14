// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("TracesListStore Partial Coverage, Continuation & Concurrency")
@MainActor
struct TracesListStorePartialCoverageTests {
    @Test("Interactive list and facet operations opt into allow_partial while public builders stay strict")
    func interactiveOperationsOptInWhilePublicBuildersStayStrict() async {
        let filter = TraceFilterState(timeRange: .last24Hours)
        #expect(filter.toSummaryQuery().allowPartial == false)
        #expect(filter.toFacetQuery().allowPartial == false)

        let coverage = TracePartialTestFixtures.makePartialCoverage()
        let page1 = TracePage(
            traces: [TracePartialTestFixtures.makeSummary(id: "trace-1", name: "POST /checkout")],
            nextCursor: "cur-v2-2",
            hasMore: true,
            coverage: coverage
        )
        let page2 = TracePage(
            traces: [TracePartialTestFixtures.makeSummary(id: "trace-2", name: "GET /cart")],
            nextCursor: nil,
            hasMore: false,
            coverage: TracePartialTestFixtures.makePartialCoverage(candidatesExamined: 7_200)
        )
        let service = FakeTraceService(
            tracesResponse: .success(page1),
            traceFacetsResponse: .success(
                TracePartialTestFixtures.makeFacetResult(matchingTraces: 42, coverage: coverage))
        )
        service.enqueueTracesResponse(.success(page1))
        service.enqueueTracesResponse(.success(page2))

        let store = TracesListStore(
            traceService: service,
            timeRange: .last24Hours,
            searchDebounceDuration: .zero,
            now: { TracePartialTestFixtures.baseDate }
        )

        await store.load()
        await store.loadNextPage()
        await store.refresh()
        await store.selectProject("game")
        await store.updateTimeRange(.last6Hours)
        _ = await store.applyDraft(TraceFilterState(timeRange: .last6Hours, project: "game", errorsOnly: true))
        await store.retryFacets()

        #expect(!service.recordedTraceQueries.isEmpty)
        #expect(service.recordedTraceQueries.allSatisfy { $0.allowPartial })
        #expect(!service.recordedTraceFacetQueries.isEmpty)
        #expect(service.recordedTraceFacetQueries.allSatisfy { $0.allowPartial })
        #expect(service.recordedTraceQueries[0].timeRange == service.recordedTraceQueries[1].timeRange)
        #expect(service.recordedTraceQueries[1].cursor == "cur-v2-2")
    }

    @Test("Continuation allows varying candidatesExamined, survives last page, and rejects 1ns drift")
    func continuationAllowsVaryingExaminedAndRejectsDrift() async {
        let initialCoverage = TracePartialTestFixtures.makePartialCoverage(
            effectiveFrom: TraceCoverageTimestamp(unixSeconds: 1_765_633_080, nanoseconds: 1),
            candidatesExamined: 10_000
        )
        let page2Coverage = TracePartialTestFixtures.makePartialCoverage(
            effectiveFrom: TraceCoverageTimestamp(unixSeconds: 1_765_633_080, nanoseconds: 1),
            candidatesExamined: 6_500
        )
        let driftedCoverage = TracePartialTestFixtures.makePartialCoverage(
            effectiveFrom: TraceCoverageTimestamp(unixSeconds: 1_765_633_080, nanoseconds: 2),
            candidatesExamined: 4_000
        )
        let trace1 = TracePartialTestFixtures.makeSummary(id: "t1", name: "GET /a")
        let trace2 = TracePartialTestFixtures.makeSummary(id: "t2", name: "GET /b")
        let trace3 = TracePartialTestFixtures.makeSummary(id: "t3", name: "GET /c")

        let service = FakeTraceService()
        service.enqueueTracesResponse(
            .success(TracePage(traces: [trace1], nextCursor: "c2", hasMore: true, coverage: initialCoverage))
        )
        service.enqueueTracesResponse(
            .success(TracePage(traces: [trace1, trace2], nextCursor: "c3", hasMore: true, coverage: page2Coverage))
        )
        service.enqueueTracesResponse(
            .success(TracePage(traces: [trace3], nextCursor: nil, hasMore: false, coverage: driftedCoverage))
        )

        let store = TracesListStore(
            traceService: service,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await store.load()
        await store.loadNextPage()
        #expect(store.summaries == [trace1, trace2])
        #expect(store.listCoverage == initialCoverage)
        #expect(store.hasMore == true)

        await store.loadNextPage()
        #expect(store.summaries == [trace1, trace2])
        #expect(store.listCoverage == initialCoverage)
        #expect(store.hasMore == false)
        #expect(store.nextCursor == nil)
        #expect(store.paginationState.error != nil)
    }

    @Test("Continuation rejects missing coverage and preserves notice when reaching exhausted last page")
    func continuationRejectsMissingCoverageAndSurvivesLastPage() async {
        let initialCoverage = TracePartialTestFixtures.makePartialCoverage()
        let trace1 = TracePartialTestFixtures.makeSummary(id: "t1", name: "GET /a")
        let trace2 = TracePartialTestFixtures.makeSummary(id: "t2", name: "GET /b")

        let missingService = FakeTraceService()
        missingService.enqueueTracesResponse(
            .success(TracePage(traces: [trace1], nextCursor: "c2", hasMore: true, coverage: initialCoverage))
        )
        missingService.enqueueTracesResponse(
            .success(TracePage(traces: [trace2], nextCursor: nil, hasMore: false, coverage: nil))
        )
        let missingStore = TracesListStore(
            traceService: missingService,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await missingStore.load()
        await missingStore.loadNextPage()
        #expect(missingStore.summaries == [trace1])
        #expect(missingStore.listCoverage == initialCoverage)
        #expect(missingStore.paginationState.error != nil)
        #expect(missingStore.hasMore == false)

        let exhaustedService = FakeTraceService()
        exhaustedService.enqueueTracesResponse(
            .success(TracePage(traces: [trace1], nextCursor: "c2", hasMore: true, coverage: initialCoverage))
        )
        exhaustedService.enqueueTracesResponse(
            .success(TracePage(traces: [trace2], nextCursor: nil, hasMore: false, coverage: initialCoverage))
        )
        let exhaustedStore = TracesListStore(
            traceService: exhaustedService,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await exhaustedStore.load()
        await exhaustedStore.loadNextPage()
        #expect(exhaustedStore.summaries == [trace1, trace2])
        #expect(exhaustedStore.hasMore == false)
        #expect(exhaustedStore.hasPartialListCoverage == true)
    }

    @Test("Refresh replaces rows and coverage atomically and preserves both on failure including empty partial")
    func refreshAtomicityAndFailedRefreshPreservation() async {
        let partialCoverage = TracePartialTestFixtures.makePartialCoverage()
        let completeCoverage = TracePartialTestFixtures.makeCompleteCoverage()
        let initialRow = TracePartialTestFixtures.makeSummary(id: "t-old", name: "GET /old")
        let refreshedRow = TracePartialTestFixtures.makeSummary(id: "t-new", name: "GET /new")

        let service = FakeTraceService(
            tracesResponse: .success(
                TracePage(traces: [initialRow], nextCursor: nil, hasMore: false, coverage: partialCoverage)
            ),
            traceFacetsResponse: .success(
                TracePartialTestFixtures.makeFacetResult(matchingTraces: 1, coverage: partialCoverage)
            )
        )
        let store = TracesListStore(
            traceService: service,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await store.load()

        service.setTracesResponse(.failure(.unreachable(message: "Timeout")))
        await store.refresh()
        #expect(store.summaries == [initialRow])
        #expect(store.listCoverage == partialCoverage)
        #expect(store.refreshError == .unreachable(message: "Timeout"))

        service.setTracesResponse(
            .success(TracePage(traces: [refreshedRow], nextCursor: nil, hasMore: false, coverage: completeCoverage))
        )
        service.setTraceFacetsResponse(
            .success(TracePartialTestFixtures.makeFacetResult(matchingTraces: 1, coverage: completeCoverage))
        )
        await store.refresh()
        #expect(store.summaries == [refreshedRow])
        #expect(store.hasPartialListCoverage == false)
        #expect(store.facets.isPartialCoverage == false)

        let emptyService = FakeTraceService(
            tracesResponse: .success(
                TracePage(traces: [], nextCursor: nil, hasMore: false, coverage: partialCoverage)
            )
        )
        let emptyStore = TracesListStore(
            traceService: emptyService,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await emptyStore.load()
        emptyService.setTracesResponse(.failure(.serverError(statusCode: 503, message: "Busy")))
        await emptyStore.refresh()
        #expect(emptyStore.summaries.isEmpty)
        #expect(emptyStore.listCoverage == partialCoverage)
        #expect(emptyStore.state.isLoaded == true)
        #expect(emptyStore.refreshError == .serverError(statusCode: 503, message: "Busy"))
    }

    @Test("Delayed stale list and facet responses cannot overwrite a newer selection")
    func delayedResponsesCannotOverwriteCurrentSelection() async {
        let partialCoverage = TracePartialTestFixtures.makePartialCoverage()
        let completeCoverage = TracePartialTestFixtures.makeCompleteCoverage()
        let staleRow = TracePartialTestFixtures.makeSummary(id: "stale", name: "GET /stale")
        let freshRow = TracePartialTestFixtures.makeSummary(id: "fresh", name: "GET /fresh")
        let stalePageGate = FakeSuspensionGate()
        let staleFacetsGate = FakeSuspensionGate()

        let service = FakeTraceService()
        service.setTracesHandler { query in
            if query.project == nil {
                try await stalePageGate.wait()
                return TracePage(traces: [staleRow], nextCursor: nil, hasMore: false, coverage: partialCoverage)
            }
            return TracePage(traces: [freshRow], nextCursor: nil, hasMore: false, coverage: completeCoverage)
        }
        service.setTraceFacetsHandler { query in
            if query.project == nil {
                try await staleFacetsGate.wait()
                return TracePartialTestFixtures.makeFacetResult(matchingTraces: 999, coverage: partialCoverage)
            }
            return TracePartialTestFixtures.makeFacetResult(matchingTraces: 1, coverage: completeCoverage)
        }

        let store = TracesListStore(
            traceService: service,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        let initialTask = Task { await store.load() }
        await stalePageGate.waitUntilArrivals(atLeast: 1)
        await staleFacetsGate.waitUntilArrivals(atLeast: 1)

        await store.selectProject("uzir")
        stalePageGate.open()
        staleFacetsGate.open()
        await initialTask.value

        #expect(store.filter.project == "uzir")
        #expect(store.summaries == [freshRow])
        #expect(store.hasPartialListCoverage == false)
        #expect(store.facets.matchingTracesCount == 1)
        #expect(store.facets.isPartialCoverage == false)
    }
}

extension TracesListStorePartialCoverageTests {
    @Test("Partial facets alone, partial list alone, facet failures, and repeated cursors behave cleanly")
    func listAndFacetCoverageStayIndependentAndRepeatedCursorStops() async {
        let partialCoverage = TracePartialTestFixtures.makePartialCoverage()
        let completeCoverage = TracePartialTestFixtures.makeCompleteCoverage()
        let row = TracePartialTestFixtures.makeSummary(id: "t1", name: "POST /login")

        let partialFacetsService = FakeTraceService(
            tracesResponse: .success(
                TracePage(traces: [row], nextCursor: nil, hasMore: false, coverage: completeCoverage)
            ),
            traceFacetsResponse: .success(
                TracePartialTestFixtures.makeFacetResult(matchingTraces: 10, coverage: partialCoverage)
            )
        )
        let partialFacetsStore = TracesListStore(
            traceService: partialFacetsService,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await partialFacetsStore.load()
        #expect(partialFacetsStore.hasPartialListCoverage == false)
        #expect(partialFacetsStore.facets.isPartialCoverage == true)

        let failedFacetsService = FakeTraceService(
            tracesResponse: .success(
                TracePage(traces: [row], nextCursor: "cur-a", hasMore: true, coverage: partialCoverage)
            ),
            traceFacetsResponse: .failure(.serverError(statusCode: 500, message: "Facet timeout"))
        )
        let partialListStore = TracesListStore(
            traceService: failedFacetsService,
            timeRange: .last24Hours,
            now: { TracePartialTestFixtures.baseDate }
        )
        await partialListStore.load()
        #expect(partialListStore.summaries == [row])
        #expect(partialListStore.hasPartialListCoverage == true)
        #expect(partialListStore.facets.status.error != nil)

        // Repeated cursor fails closed without losing loaded rows or listCoverage.
        await partialListStore.loadNextPage()
        #expect(partialListStore.summaries == [row])
        #expect(partialListStore.listCoverage == partialCoverage)
        #expect(partialListStore.hasMore == false)
        #expect(partialListStore.paginationState.error != nil)
    }
}

private enum TracePartialTestFixtures {
    nonisolated static let baseDate = Date(timeIntervalSince1970: 1_765_706_400)

    static func makePartialCoverage(
        effectiveFrom: TraceCoverageTimestamp = TraceCoverageTimestamp(unixSeconds: 1_765_693_080),
        candidatesExamined: Int64 = 10_000,
        candidateLimit: Int64 = 10_000
    ) -> TraceQueryCoverage {
        let requestedTo = TraceCoverageTimestamp(unixSeconds: 1_765_706_400)
        let requestedFrom = TraceCoverageTimestamp(unixSeconds: 1_765_706_400 - 86_400)
        return TraceQueryCoverage(
            isPartial: true,
            reason: .materializedTraceLimit,
            requestedFromTimestamp: requestedFrom,
            requestedToTimestamp: requestedTo,
            effectiveFromTimestamp: effectiveFrom,
            effectiveToTimestamp: requestedTo,
            candidatesExamined: candidatesExamined,
            candidateLimit: candidateLimit
        )
    }

    static func makeCompleteCoverage() -> TraceQueryCoverage {
        let requestedTo = TraceCoverageTimestamp(unixSeconds: 1_765_706_400)
        let requestedFrom = TraceCoverageTimestamp(unixSeconds: 1_765_706_400 - 86_400)
        return TraceQueryCoverage(
            isPartial: false,
            reason: nil,
            requestedFromTimestamp: requestedFrom,
            requestedToTimestamp: requestedTo,
            effectiveFromTimestamp: requestedFrom,
            effectiveToTimestamp: requestedTo,
            candidatesExamined: 42,
            candidateLimit: 10_000
        )
    }

    static func makeSummary(id: String, name: String) -> TraceSummary {
        TraceSummary(
            traceID: id,
            projectID: "1",
            name: name,
            startedAt: baseDate.addingTimeInterval(-1),
            lastActivityAt: baseDate,
            durationMilliseconds: 1_000,
            services: ["api"],
            spanCount: 4,
            transactionCount: 1,
            errorCount: 0
        )
    }

    static func makeFacetResult(
        matchingTraces: Int64,
        coverage: TraceQueryCoverage?
    ) -> TraceFacetsResult {
        TraceFacetsResult(
            from: baseDate.addingTimeInterval(-86_400),
            to: baseDate,
            matchingTraces: matchingTraces,
            fields: [
                TraceFacetField(
                    promotedField: .service,
                    matchingTraces: matchingTraces,
                    values: [TraceFacetValue(value: "api", count: matchingTraces)]
                )
            ],
            fieldsTruncated: false,
            coverage: coverage
        )
    }
}
