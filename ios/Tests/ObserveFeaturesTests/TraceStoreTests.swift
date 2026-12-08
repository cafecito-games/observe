// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("TraceStore & TracesListStore")
@MainActor
struct TraceStoreTests {
    @Test("Standalone route entry by traceID loads populated contract fixture with logs and issue correlation")
    func standaloneRouteLoadFromPopulatedFixture() async throws {
        let fakeService = try FakeTraceService.populated()
        let fixture = try ObserveContractFixtures.populatedTrace()

        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last6Hours,
            traceService: fakeService
        )

        #expect(store.state.isIdle)
        await store.loadIfNeeded()

        #expect(fakeService.fetchTraceCallCount == 1)
        #expect(fakeService.recordedTraceIDs == [fixture.traceID])

        let waterfall = try #require(store.waterfall)
        #expect(waterfall.hasSpans)
        #expect(waterfall.title == "world.tick")
        #expect(waterfall.rows.count == 2)
        #expect(waterfall.rows[0].spanID == "2f779ba699f4aa3e")
        #expect(waterfall.rows[0].depth == 0)
        #expect(waterfall.rows[1].spanID == "9a2a71eaff935c61")
        #expect(waterfall.rows[1].depth == 1)

        let rootRow = waterfall.rows[0]
        #expect(rootRow.correlatedLogCount == 2)
        #expect(rootRow.relatedIssue?.groupID == "caf4e5ec1a9fdf91")
        #expect(rootRow.relatedIssue?.isDirectSpanMatch == true)
        #expect(store.selectedSpan?.spanID == rootRow.spanID)
    }

    @Test("Unknown trace ID surfaces trace-specific not-found failure and recovers on retry")
    func unknownTraceIDFailureAndRetry() async throws {
        let missingID = "deadbeef00000000deadbeef00000000"
        let fakeService = FakeTraceService.failing(with: .notFound(message: "Trace not found on server."))
        let store = TraceStore(
            traceID: missingID,
            timeRange: .last1Hour,
            traceService: fakeService
        )

        await store.load()

        let error = try #require(store.state.error)
        #expect(error == .notFound(message: "Trace not found on server."))

        let guidance = store.failureGuidance(for: error)
        #expect(guidance.title == "Trace not found")
        #expect(guidance.isRetryable == true)
        #expect(guidance.requiresReenrollment == false)

        let populated = try ObserveContractFixtures.populatedTrace()
        fakeService.setTraceResponse(.success(populated))
        await store.retry()

        #expect(fakeService.fetchTraceCallCount == 2)
        #expect(store.waterfall?.hasSpans == true)
    }

    @Test("Bundle with zero spans loads cleanly into an empty waterfall state")
    func emptyBundleWithNoSpans() async throws {
        let fakeService = try FakeTraceService.empty()
        let store = TraceStore(
            traceID: "00000000000000000000000000000000",
            timeRange: .last1Hour,
            traceService: fakeService
        )

        await store.load()

        let waterfall = try #require(store.waterfall)
        #expect(waterfall.hasSpans == false)
        #expect(waterfall.rows.isEmpty)
        #expect(waterfall.totalDurationMilliseconds == 0)
        #expect(store.selectedSpan == nil)
        #expect(store.viewport.visibleDurationMilliseconds == 0)
    }

    @Test("Selecting a span exposes attributes and drives scoped Logs and Issue detail navigation")
    func spanSelectionNavigatesToScopedLogsAndIssueDetail() async throws {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let fakeService = FakeTraceService(traceResponse: .success(fixture.bundle))
        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last24Hours,
            traceService: fakeService
        )
        await store.load()

        let selected = try #require(store.selectedSpan)
        #expect(selected.spanID == "span-pg-err")
        #expect(
            selected.attributes.map(\.chipText) == ["db.pool.waiters=7", "db.system=postgres", "stmt=orders_fetch"])

        let router = AppRouter(selectedTab: .traces)
        store.openLogsForSelectedSpan(using: router)
        #expect(router.selectedTab == .logs)
        guard case .scoped(let logScope) = router.logsPath.last else {
            Issue.record("Expected scoped log route on logsPath")
            return
        }
        #expect(logScope.traceID == fixture.traceID)
        #expect(logScope.service == "postgres")
        if case .absolute(let from, let to) = logScope.timeRange {
            #expect(from <= fixture.errorSpan.startTimestamp)
            #expect(to >= fixture.errorSpan.endTimestamp)
            #expect(to.timeIntervalSince(from) < 1.2)
        } else {
            Issue.record("Expected span-bounded absolute TimeRange on LogScope")
        }

        store.openRelatedIssueForSelectedSpan(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath.last == .issueDetail(groupID: "grp-pg-timeout", timeRange: .last24Hours))
    }

    @Test("Focusing a 3ms span via TraceStore zooms cleanly and resets back to Fit")
    func focusShortSpanAndResetZoom() async throws {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: FakeTraceService(traceResponse: .success(fixture.bundle))
        )
        await store.load()

        store.zoomToSpan("span-audit")
        #expect(store.selectedSpanID == "span-audit")
        let focusedRow = try #require(store.selectedSpan)
        let geometry = store.barGeometry(for: focusedRow, trackWidthPoints: 160)
        #expect(geometry.isSubPixelIndicator == false)
        #expect(geometry.exactWidthPoints >= 35.0)

        store.resetZoom()
        #expect(store.viewport.isZoomed == false)
        #expect(store.activeZoomPreset == .fit)
    }

    @Test("Re-enrolment callback fires on unauthorized errors and refresh preserves selected span")
    func reenrollmentAndRefreshPreserveSelection() async throws {
        var escalatedErrors: [ObserveError] = []
        let failingService = FakeTraceService.failing(with: .unauthorized(statusCode: 401, message: "revoked"))
        let unauthorizedStore = TraceStore(
            traceID: "trace-unauth",
            timeRange: .last1Hour,
            traceService: failingService,
            onReenrollmentRequired: { error in
                escalatedErrors.append(error)
            }
        )
        await unauthorizedStore.load()
        #expect(escalatedErrors.count == 1)
        #expect(escalatedErrors.first?.requiresReenrollment == true)

        let populatedService = try FakeTraceService.populated()
        let fixture = try ObserveContractFixtures.populatedTrace()
        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: populatedService
        )
        await store.load()
        store.selectSpan("9a2a71eaff935c61")
        #expect(store.selectedSpanID == "9a2a71eaff935c61")

        await store.refresh()
        #expect(populatedService.invalidateCacheCallCount == 1)
        #expect(store.selectedSpanID == "9a2a71eaff935c61")
    }

    @Test("TracesListStore loads recent transactions, filters, and navigates by selection or direct trace ID")
    func tracesListStoreLoadsFiltersAndOpensTrace() async throws {
        let fakeService = try FakeTraceService.populated()
        let listStore = TracesListStore(
            traceService: fakeService,
            timeRange: .last6Hours
        )

        await listStore.loadIfNeeded()
        #expect(fakeService.fetchTransactionsCallCount == 1)
        #expect(fakeService.recordedTransactionQueries.first?.timeRange == .last6Hours)
        #expect(listStore.filteredTransactions.count == 1)

        listStore.traceIDInput = "gameserver"
        #expect(listStore.filteredTransactions.count == 1)

        listStore.traceIDInput = "custom-trace-id-123"
        #expect(listStore.filteredTransactions.isEmpty)
        #expect(listStore.canOpenLookupTraceID == true)

        let router = AppRouter(selectedTab: .traces)
        let opened = listStore.openLookupTrace(using: router)
        #expect(opened == true)
        #expect(router.tracesPath.last == .traceDetail(traceID: "custom-trace-id-123", timeRange: .last6Hours))

        await listStore.updateTimeRange(.last24Hours)
        #expect(fakeService.fetchTransactionsCallCount == 2)
        #expect(fakeService.recordedTransactionQueries.last?.timeRange == .last24Hours)
    }
}
