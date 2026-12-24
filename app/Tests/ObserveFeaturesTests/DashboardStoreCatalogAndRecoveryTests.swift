// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardStore — Last-Good Retention, Cache Invalidation, Atomic Revisions, and Reenrollment")
@MainActor
struct DashboardStoreCatalogAndRecoveryTests {
    @Test("Last-good widget data survives transient refresh failure with truthful refreshError")
    func preservesLastGoodDataOnRefreshFailure() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let services = FakeObserveServices()
        let failNext = LockedTestBox(false)
        let transientError = ObserveError.serverError(statusCode: 502, message: "gateway timeout")
        services.metrics.setMetricQueryHandler { query in
            if failNext.value {
                throw transientError
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 77, at: clock.now)
        }

        let pos = DashboardStoreTestBoards.pos()
        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "resilient",
            rows: [[DashboardWidget(position: pos, kind: .known(.stat), metric: "req.rate")]]
        )
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services, clock: clock)

        await store.refresh()
        #expect(store.lastRefreshedAt == DashboardRuntimeTestFixtures.baseNow)

        clock.advance(by: 30)
        failNext.value = true
        await store.refresh()

        let kept = DashboardStoreTestBoards.metricValue(in: store, at: pos)
        #expect(kept?.primary.series.first?.points.first?.value(for: .avg) == 77)
        #expect(store.widgetState(at: pos)?.executionState?.refreshError == transientError)
        #expect(store.refreshError == transientError)
        #expect(store.lastRefreshedAt == DashboardRuntimeTestFixtures.baseNow)

        clock.advance(by: 30)
        failNext.value = false
        await store.refresh()
        #expect(store.refreshError == nil)
        #expect(store.widgetState(at: pos)?.executionState?.refreshError == nil)
        #expect(store.lastRefreshedAt == DashboardRuntimeTestFixtures.baseNow.addingTimeInterval(60))
    }

    @Test("Manual refresh invalidates only relevant service caches used by the open board")
    func manualRefreshInvalidatesRelevantServiceCachesOnly() async {
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { DashboardRuntimeTestFixtures.makeMetricResult(name: $0.name) }
        services.alerts.setResponse(.success(DashboardRuntimeTestFixtures.makeAlertSnapshot()))

        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "cache-scope",
            rows: [
                [
                    DashboardWidget(
                        position: DashboardStoreTestBoards.pos("s1", 0, 0),
                        kind: .known(.stat),
                        metric: "cpu.load"
                    ),
                    DashboardWidget(
                        position: DashboardStoreTestBoards.pos("s1", 0, 1),
                        kind: .known(.alertStatus)
                    ),
                ]
            ]
        )
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)

        await store.refresh()
        #expect(services.metrics.invalidateCacheCallCount == 0)

        await store.manualRefresh()
        #expect(services.metrics.invalidateCacheCallCount == 1)
        #expect(services.alerts.invalidateCacheCallCount == 1)
        #expect(services.issues.invalidateCacheCallCount == 0)
        #expect(services.logs.invalidateCacheCallCount == 0)
        #expect(services.traces.invalidateCacheCallCount == 0)
        #expect(services.sessions.invalidateCacheCallCount == 0)
    }

    @Test("Atomic catalog revision updates retain last-good document on decode failure and swap cleanly on success")
    func handlesAtomicRevisionUpdatesAndDecodeFailures() async {
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(
                name: query.name,
                value: query.name == "metric.v2" ? 200 : 100
            )
        }

        let pos = DashboardStoreTestBoards.pos()
        let docV1 = DashboardStoreTestBoards.singleSectionBoard(
            id: "rev-board",
            title: "Board v1",
            rows: [[DashboardWidget(position: pos, kind: .known(.stat), metric: "metric.v1")]]
        )
        let docV2 = DashboardStoreTestBoards.singleSectionBoard(
            id: "rev-board",
            title: "Board v2",
            rows: [[DashboardWidget(position: pos, kind: .known(.stat), metric: "metric.v2")]]
        )
        let recordV2 = DashboardRuntimeTestFixtures.makePublishedRecord(
            document: docV2,
            revision: 2,
            updatedAt: DashboardRuntimeTestFixtures.baseNow.addingTimeInterval(120)
        )
        let store = await DashboardStoreTestBoards.makeStore(
            for: docV1,
            revision: 1,
            services: services,
            sleeper: sleeper
        )

        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(store.activeRevision == 1)

        let decodeError = ObserveError.decodingFailed(message: "corrupt revision 2")
        let summaryV2 = DashboardStoreTestBoards.makeRevisionSummary(name: "rev-board", title: "Board v2", revision: 2)
        services.dashboards.setListResponse(.success([summaryV2]))
        services.dashboards.setRecordHandler { _ in throw decodeError }

        await store.refreshCatalogAndSync()
        #expect(store.activeDocument?.title == "Board v1")
        #expect(store.activeRevision == 1)
        #expect(store.documentRefreshError == decodeError)
        #expect(DashboardStoreTestBoards.metricValue(in: store, at: pos)?.primary.name == "metric.v1")

        services.dashboards.setRecordHandler { _ in recordV2 }
        await store.refreshCatalogAndSync()
        await store.waitForActiveRefresh()

        #expect(store.activeDocument?.title == "Board v2")
        #expect(store.activeRevision == 2)
        #expect(store.documentRefreshError == nil)
        #expect(DashboardStoreTestBoards.metricValue(in: store, at: pos)?.primary.name == "metric.v2")
        store.onDisappear()
    }

    @Test("Terminal auth or pinning errors stop all polling and streams and notify shell exactly once")
    func terminalAuthAndPinningErrorsCancelWorkAndNotifyOnce() async {
        let sleeper = DashboardSleepController()
        let services = FakeObserveServices()
        let tailChannel = services.logs.enqueueTailChannel()
        let authError = ObserveError.unauthorized(statusCode: 401, message: "revoked token")
        services.metrics.setMetricQueryHandler { _ in throw authError }
        services.alerts.setResponse(.failure(authError))

        var reenrollmentErrors: [ObserveError] = []
        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "auth-board",
            rows: [
                [
                    DashboardWidget(
                        position: DashboardStoreTestBoards.pos("s1", 0, 0),
                        kind: .known(.stat),
                        metric: "m.1"
                    ),
                    DashboardWidget(
                        position: DashboardStoreTestBoards.pos("s1", 0, 1),
                        kind: .known(.stat),
                        metric: "m.2"
                    ),
                    DashboardWidget(position: DashboardStoreTestBoards.pos("s1", 0, 2), kind: .known(.alertStatus)),
                    DashboardWidget(
                        position: DashboardStoreTestBoards.pos("s1", 0, 3),
                        kind: .known(.logStream),
                        levels: [.error]
                    ),
                ]
            ]
        )
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            sleeper: sleeper,
            onReenrollmentRequired: { reenrollmentErrors.append($0) }
        )

        store.onAppear()
        await store.waitForActiveRefresh()
        await DashboardRuntimeTestFixtures.waitUntil { tailChannel.isTerminated || !tailChannel.isConnected }

        #expect(store.isReenrollmentBlocked)
        #expect(!store.isPollingActive)
        #expect(store.activeLogStreamKeys.isEmpty)
        #expect(reenrollmentErrors == [authError])

        let callsBeforeForeground = services.metrics.fetchMetricsCallCount
        store.handleScenePhaseChange(.background)
        store.handleScenePhaseChange(.active)
        await Task.yield()
        #expect(!store.isPollingActive)
        #expect(services.metrics.fetchMetricsCallCount == callsBeforeForeground)
        #expect(reenrollmentErrors.count == 1)
    }
}
