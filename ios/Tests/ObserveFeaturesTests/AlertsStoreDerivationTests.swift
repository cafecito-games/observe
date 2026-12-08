// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("AlertsStore — Snapshot Derivation, Sparkline Filtering, and Empty State")
struct AlertsStoreDerivationTests {
    @Test("Contract fixture derives summary counts, firing card values, and fetches sparkline only for firing rule")
    @MainActor
    func populatedContractFixtureDerivesCountsAndFiringSparklineOnly() async throws {
        let alertService = try FakeAlertService.populated()
        let metricService = try FakeMetricService.populated()
        let store = AlertsStoreTestFixtures.makeStore(alertService: alertService, metricService: metricService)

        await store.refresh()

        let presentation = try #require(store.presentation)
        #expect(presentation.counts == NowSummaryCounts(firing: 1, pending: 0, healthy: 1))
        #expect(!presentation.showsHealthyEmptyState)
        #expect(presentation.firing.count == 1)
        #expect(presentation.pending.isEmpty)
        #expect(presentation.resolvedToday.isEmpty)

        let firingRule = try #require(presentation.firing.first)
        #expect(firingRule.ruleID == "slow-tick-p99")
        #expect(firingRule.groupKey == "server_id=node-1")
        #expect(firingRule.severity == .critical)
        #expect(firingRule.durationLabel == "6m")
        #expect(firingRule.thresholdMultipleLabel == "1.2× threshold")
        #expect(firingRule.formattedValue == "49.9ms")
        #expect(firingRule.chartThreshold == ObserveChartThreshold.above(40, severity: .critical))

        let sparklineData = try #require(firingRule.sparklineState?.value)
        #expect(sparklineData.points.count == 1)
        #expect(sparklineData.unit == .milliseconds)

        #expect(metricService.fetchMetricsCallCount == 1)
        let recordedQuery = try #require(metricService.recordedMetricQueries.first)
        #expect(recordedQuery.name == "game.tick.duration_ms")
        #expect(recordedQuery.aggregations == [.p99])
        #expect(recordedQuery.whereFilters == ["server_id": "node-1"])
    }

    @Test("Sparkline series are fetched ONLY for firing and pending metric rules, never healthy or non-metric rules")
    @MainActor
    func fetchesSparklinesStrictlyForFiringAndPendingMetricRules() async throws {
        let snapshot = AlertsStoreTestFixtures.makeMixedFiringPendingAndHealthySnapshot()
        let alertService = FakeAlertService(response: .success(snapshot))
        let metricService = AlertsStoreTestFixtures.makeSampleMetricService()
        let store = AlertsStoreTestFixtures.makeStore(alertService: alertService, metricService: metricService)

        await store.refresh()

        let presentation = try #require(store.presentation)
        #expect(presentation.counts == NowSummaryCounts(firing: 2, pending: 1, healthy: 14))

        #expect(metricService.fetchMetricsCallCount == 2)
        let queriedMetrics = Set(metricService.recordedMetricQueries.map(\.name))
        #expect(queriedMetrics == ["api.latency_ms", "sessions.crash_free_pct"])
        #expect(store.sparklines.count == 2)
        #expect(store.sparklines["api-latency-p99:service=checkout-api,env=prod"]?.isLoaded == true)
        #expect(store.sparklines["crash-free-rate:service=ios-app"]?.isLoaded == true)
        #expect(store.sparklines["error-log-spike"] == nil)
    }

    @Test("Orders pending and resolved-today sections by severity then recency from snapshot history alone")
    @MainActor
    func ordersPendingAndResolvedTodayBySeverityThenRecency() async throws {
        let snapshot = AlertsStoreTestFixtures.makeOrderingSnapshot()
        let alertService = FakeAlertService(response: .success(snapshot))
        let metricService = FakeMetricService()
        let store = AlertsStoreTestFixtures.makeStore(alertService: alertService, metricService: metricService)

        await store.refresh()

        let presentation = try #require(store.presentation)
        #expect(alertService.fetchAlertsCallCount == 1)
        #expect(
            presentation.pending.map(\.ruleID) == [
                "pending-critical",
                "pending-warning-newer",
                "pending-warning-older",
            ]
        )
        #expect(
            presentation.resolvedToday.map(\.ruleID) == [
                "resolved-critical-rule",
                "resolved-warning-newer",
                "resolved-warning-older",
                "resolved-info-rule",
            ]
        )
        #expect(presentation.resolvedToday[1].relativeTimeLabel == "14m ago")
    }

    @Test("Nothing firing renders deliberate healthy empty state with zero metric calls")
    @MainActor
    func deliberateHealthyEmptyState() async throws {
        let metricService = FakeMetricService()
        let emptyStore = AlertsStoreTestFixtures.makeStore(
            alertService: try FakeAlertService.empty(),
            metricService: metricService
        )
        await emptyStore.refresh()

        let emptyPresentation = try #require(emptyStore.presentation)
        #expect(emptyPresentation.counts == NowSummaryCounts(firing: 0, pending: 0, healthy: 0))
        #expect(emptyPresentation.showsHealthyEmptyState)
        #expect(metricService.fetchMetricsCallCount == 0)

        let now = AlertsStoreTestFixtures.fixtureNow
        let healthyOnlySnapshot = AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: "cpu-ok",
                    status: .ok,
                    severity: .warning,
                    since: now.addingTimeInterval(-3_600),
                    lastEvaluatedAt: now,
                    lastValue: 0.4,
                    lastMessage: "Metric host.cpu.load (avg) = 0.4 within threshold (> 4.0)"
                )
            ],
            history: [
                AlertTransition(
                    id: 10,
                    ruleID: "cpu-ok",
                    transitionedAt: now.addingTimeInterval(-840),
                    fromStatus: .firing,
                    toStatus: .ok,
                    summary: "Metric host.cpu.load (avg) = 1.1 within threshold (> 4.0)",
                    notified: true
                )
            ]
        )
        let healthyStore = AlertsStoreTestFixtures.makeStore(
            alertService: FakeAlertService(response: .success(healthyOnlySnapshot)),
            metricService: metricService
        )
        await healthyStore.refresh()

        let healthyPresentation = try #require(healthyStore.presentation)
        #expect(healthyPresentation.counts == NowSummaryCounts(firing: 0, pending: 0, healthy: 1))
        #expect(healthyPresentation.showsHealthyEmptyState)
        #expect(healthyPresentation.resolvedToday.count == 1)
        #expect(metricService.fetchMetricsCallCount == 0)
    }

    @Test("Prunes cached sparklines when a previously firing rule recovers to ok")
    @MainActor
    func prunesSparklinesWhenRuleRecoversToHealthy() async throws {
        let alertService = try FakeAlertService.populated()
        let metricService = try FakeMetricService.populated()
        let store = AlertsStoreTestFixtures.makeStore(alertService: alertService, metricService: metricService)

        await store.refresh()
        #expect(store.sparklines.count == 1)
        #expect(metricService.fetchMetricsCallCount == 1)

        alertService.setResponse(.success(try ObserveContractFixtures.emptyAlerts()))
        await store.refresh()

        #expect(store.sparklines.isEmpty)
        #expect(metricService.fetchMetricsCallCount == 1)
    }
}
