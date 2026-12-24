// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Time Series Compare — Runtime Degradation, Cache Isolation & Auth")
@MainActor
struct DashboardTimeSeriesCompareRuntimeTests {
    private static let pos = DashboardStoreTestBoards.pos("s1", 0, 0)

    private static func makeSimpleBoard(compare: DashboardCompareMode = .previousWindow) -> DashboardDocument {
        DashboardStoreTestBoards.singleSectionBoard(
            id: "ts-compare-runtime",
            rows: [
                [
                    DashboardWidget(
                        position: pos,
                        kind: .known(.timeseries),
                        metric: "http.latency",
                        aggregation: .avg,
                        compare: compare
                    )
                ]
            ]
        )
    }

    private static func makeScopedBoard() -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "ts-scope",
            title: "Scope Isolation",
            project: "api",
            range: "1h",
            refresh: "30s",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Section 1",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: pos,
                                    kind: .known(.timeseries),
                                    metric: "http.requests",
                                    whereFilters: ["env": "$env"],
                                    compare: .offset("168h")
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    @Test("Baseline failure leaves current lines loaded with baselineError and never substitutes cached baseline")
    func baselineFailureDegradesGracefullyWithoutCachedBaselineSubstitution() async throws {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let services = FakeObserveServices()
        let failBaseline = LockedTestBox(false)

        services.metrics.setMetricQueryHandler { query in
            if case .absolute(_, let to) = query.timeRange, to < clock.now.addingTimeInterval(-60) {
                if failBaseline.value {
                    throw ObserveError.serverError(statusCode: 500, message: "baseline unavailable")
                }
                return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 80, at: to)
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 120, at: clock.now)
        }

        let store = await DashboardStoreTestBoards.makeStore(
            for: Self.makeSimpleBoard(),
            services: services,
            clock: clock
        )
        await store.refresh()

        let firstExec = try #require(store.widgetState(at: Self.pos)?.executionState)
        #expect(firstExec.baselineError == nil && firstExec.refreshError == nil)
        if case .loaded(.metric(let primary, let previous)) = firstExec.loadState {
            #expect(primary.series.first?.points.first?.values["avg"] == 120)
            #expect(previous?.series.first?.points.first?.values["avg"] == 80)
        } else {
            Issue.record("Expected loaded primary + baseline metric data")
        }

        clock.advance(by: 30)
        failBaseline.value = true
        await store.refresh()

        let degraded = try #require(store.widgetState(at: Self.pos)?.executionState)
        #expect(degraded.refreshError == nil)
        #expect(degraded.baselineError == ObserveError.serverError(statusCode: 500, message: "baseline unavailable"))
        if case .loaded(.metric(let primary, let previous)) = degraded.loadState {
            #expect(primary.series.first?.points.first?.values["avg"] == 120)
            #expect(previous == nil)
        } else {
            Issue.record("Expected degraded primary-only metric data without cached baseline")
        }
    }

    @Test("Primary failure fails widget even when baseline succeeds")
    func primaryFailureDoesNotRenderOrphanBaseline() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let services = FakeObserveServices()
        let primaryErr = ObserveError.serverError(statusCode: 503, message: "primary failed")

        services.metrics.setMetricQueryHandler { query in
            if case .absolute(_, let to) = query.timeRange, to < clock.now.addingTimeInterval(-60) {
                return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 80, at: to)
            }
            throw primaryErr
        }

        let store = await DashboardStoreTestBoards.makeStore(
            for: Self.makeSimpleBoard(),
            services: services,
            clock: clock
        )
        await store.refresh()

        #expect(store.widgetState(at: Self.pos)?.loadState == .failed(primaryErr))
    }

    @Test("Changing variable or range invalidates lastGoodWidgets and discards late responses")
    func scopeChangeInvalidatesCacheAndDiscardsLateGeneration() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let services = FakeObserveServices()
        let slowProdGate = FakeSuspensionGate()

        services.metrics.setMetricQueryHandler { query in
            let env = query.whereFilters["env"] ?? ""
            if env == "prod" {
                try await slowProdGate.wait()
            }
            let end = if case .absolute(_, let to) = query.timeRange { to } else { clock.now }
            return DashboardRuntimeTestFixtures.makeMetricResult(
                name: query.name,
                value: env == "staging" ? 55 : 11,
                at: end
            )
        }

        let store = await DashboardStoreTestBoards.makeStore(
            for: Self.makeScopedBoard(),
            services: services,
            clock: clock
        )
        let firstRefresh = Task { await store.refresh() }
        await slowProdGate.waitUntilArrivals(atLeast: 1)

        store.setSelectedVariable("staging", for: "env")
        await store.refresh()
        slowProdGate.releaseAll()
        await firstRefresh.value

        if case .loaded(.metric(let primary, let previous)) = store.widgetState(at: Self.pos)?.loadState {
            #expect(primary.series.first?.points.first?.values["avg"] == 55)
            #expect(previous?.series.first?.points.first?.values["avg"] == 55)
        } else {
            Issue.record("Expected staging primary + baseline data without stale prod overwrite")
        }

        let rangeGate = FakeSuspensionGate()
        services.metrics.setMetricQueryHandler { query in
            try await rangeGate.wait()
            let end = if case .absolute(_, let to) = query.timeRange { to } else { clock.now }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 77, at: end)
        }
        store.setRangeOverride(.last6Hours)
        let rangeTask = Task { await store.refresh() }
        await rangeGate.waitUntilArrivals(atLeast: 1)
        #expect(store.widgetState(at: Self.pos)?.loadState == .loading)
        rangeGate.releaseAll()
        await rangeTask.value

        if case .loaded(.metric(let primary, _)) = store.widgetState(at: Self.pos)?.loadState {
            #expect(primary.series.first?.points.first?.values["avg"] == 77)
        } else {
            Issue.record("Expected refreshed 6h data")
        }
    }

    @Test("401 on baseline triggers re-enrolment and 403 surfaces baselineError without substituting stale data")
    func authFailuresOnBaselineHandleReenrollmentAndForbiddenTruthfully() async {
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let board = Self.makeSimpleBoard()
        let unauthorizedError = ObserveError.unauthorized(statusCode: 401, message: "revoked")

        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            if case .absolute(_, let to) = query.timeRange, to < clock.now.addingTimeInterval(-60) {
                throw unauthorizedError
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: clock.now)
        }
        var reenrollErrors: [ObserveError] = []
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            clock: clock,
            onReenrollmentRequired: { reenrollErrors.append($0) }
        )
        await store.refresh()
        #expect(store.isReenrollmentBlocked)
        #expect(reenrollErrors == [unauthorizedError])

        let forbiddenError = ObserveError.unauthorized(statusCode: 403, message: "forbidden")
        let forbiddenServices = FakeObserveServices()
        forbiddenServices.metrics.setMetricQueryHandler { query in
            if case .absolute(_, let to) = query.timeRange, to < clock.now.addingTimeInterval(-60) {
                throw forbiddenError
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: clock.now)
        }
        let forbiddenStore = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: forbiddenServices,
            clock: clock
        )
        await forbiddenStore.refresh()
        #expect(!forbiddenStore.isReenrollmentBlocked)
        #expect(forbiddenStore.widgetState(at: Self.pos)?.executionState?.baselineError == forbiddenError)
        if case .loaded(.metric(_, let previous)) = forbiddenStore.widgetState(at: Self.pos)?.loadState {
            #expect(previous == nil)
        } else {
            Issue.record("Expected primary loaded with nil baseline on 403")
        }
    }
}
