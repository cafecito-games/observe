// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("AlertDetailStore — Loading, Ranges & Baseline")
@MainActor
struct AlertDetailStoreTests {
    private let now = AlertDetailTestFixtures.fixtureNow

    @Test("Deep-link entry loads rule, series, timeline, and correlations from route value alone")
    func deepLinkLoadsWithoutVisitingNow() async throws {
        let populatedAlerts = try ObserveContractFixtures.populatedAlerts()
        let alertService = FakeAlertService(response: .success(populatedAlerts))
        let metricService = try FakeMetricService.populated()
        let logService = try FakeLogService.populated()
        let issueService = try FakeIssueService.populated()
        let traceService = try FakeTraceService.populated()

        let store = AlertDetailStore(
            ruleID: "slow-tick-p99",
            initialTimeRange: .last1Hour,
            alertService: alertService,
            metricService: metricService,
            logService: logService,
            issueService: issueService,
            traceService: traceService,
            now: { Date(timeIntervalSince1970: 1_796_743_876) },
            calendar: AlertDetailTestFixtures.gregorianCalendar,
            timeZone: AlertDetailTestFixtures.gmtTimeZone
        )

        await store.load()

        #expect(alertService.fetchAlertsCallCount == 1)
        #expect(store.ruleState.value?.ruleID == "slow-tick-p99")
        #expect(store.ruleState.value?.status == .firing)
        #expect(store.ruleState.value?.metadata.metricName == "game.tick.duration_ms")
        #expect(store.series.isLoaded)
        #expect(store.series.value?.threshold?.value == 40)
        #expect(store.timeline != nil)
        #expect(store.correlatedLogs.isLoaded)
        #expect(store.correlatedIssue.isLoaded)
        #expect(store.slowestTrace.isLoaded)
    }

    @Test("Deep-link to unknown rule ID fails cleanly with notFound")
    func deepLinkUnknownRuleFailsNotFound() async {
        let store = AlertDetailTestFixtures.makeStore(ruleID: "does-not-exist")
        await store.load()

        #expect(store.ruleState.isFailed)
        if case .failed(.notFound) = store.ruleState {
            // Expected missing rule failure.
        } else {
            Issue.record("Expected .failed(.notFound), got \(store.ruleState)")
        }
    }

    @Test("Range change re-queries series with appropriate TimeRange step and re-queries all correlations")
    func rangeChangeRequeriesWithSensibleStepAndCorrelations() async {
        let metricService = FakeMetricService(
            metricQueryResponse: .success(AlertDetailTestFixtures.makeLatencyMetricResult(now: now))
        )
        let logService = FakeLogService(
            response: .success(AlertDetailTestFixtures.makeCorrelatedLogsPage(now: now))
        )
        let issueService = FakeIssueService(
            issuesResponse: .success(AlertDetailTestFixtures.makeCorrelatedIssues(now: now))
        )
        let traceService = FakeTraceService(
            transactionsResponse: .success(AlertDetailTestFixtures.makeCorrelatedTransactions(now: now))
        )
        let store = AlertDetailTestFixtures.makeStore(
            initialTimeRange: .last1Hour,
            metricService: metricService,
            logService: logService,
            issueService: issueService,
            traceService: traceService
        )

        await store.load()
        metricService.resetRecordedCalls()
        logService.resetRecordedCalls()
        issueService.resetRecordedCalls()
        traceService.resetRecordedCalls()

        let expectedSteps: [(TimeRange, TimeInterval)] = [
            (.last15Minutes, 10),
            (.last6Hours, 60),
            (.last24Hours, 300),
            (.last7Days, 3_600),
        ]

        for (range, expectedStep) in expectedSteps {
            await store.setTimeRange(range)
            #expect(store.activeTimeRange == range)
            #expect(store.series.value?.step == expectedStep)
            #expect(metricService.recordedMetricQueries.last?.timeRange == range)
            #expect(metricService.recordedMetricQueries.last?.step == expectedStep)
            #expect(logService.recordedLogQueries.last?.timeRange == range)
            #expect(traceService.recordedTransactionQueries.last?.timeRange == range)
        }

        #expect(issueService.fetchIssuesCallCount == expectedSteps.count)
    }

    @Test("Rapid range switch cancels stale in-flight load and preserves latest range result")
    func rapidRangeSwitchCancelsStaleLoad() async {
        let slow1hGate = FakeSuspensionGate()
        let metricService = FakeMetricService()
        let result1h = AlertDetailTestFixtures.makeLatencyMetricResult(now: now)
        let result6h = AlertDetailTestFixtures.makeCustomMetricResult(
            now: now,
            windowDuration: 6 * 3_600,
            step: 60,
            samples: [(-3_600, 320), (0, 999)]
        )

        metricService.setMetricQueryHandler { query in
            if query.timeRange == .last1Hour {
                try await slow1hGate.wait()
                return result1h
            }
            return result6h
        }

        let store = AlertDetailTestFixtures.makeStore(
            initialTimeRange: .last1Hour,
            metricService: metricService
        )

        let initialLoadTask = Task { await store.load() }
        await slow1hGate.waitUntilArrivals(atLeast: 1)

        await store.setTimeRange(.last6Hours)
        slow1hGate.open()
        await initialLoadTask.value

        #expect(store.activeTimeRange == .last6Hours)
        #expect(store.series.value?.timeRange == .last6Hours)
        #expect(store.series.value?.currentValue == 999)
    }

    @Test("24h baseline lookback computes quiet median even when active 15m window is fully breaching")
    func baselineLookbackComputesQuietMedianForAllBreachingWindow() async {
        let metricService = FakeMetricService()
        let breaching15m = AlertDetailTestFixtures.makeCustomMetricResult(
            now: now,
            windowDuration: 15 * 60,
            step: 10,
            samples: [(-600, 920), (-300, 1_100), (0, 1_284)]
        )
        let lookback24h = AlertDetailTestFixtures.makeCustomMetricResult(
            now: now,
            windowDuration: 24 * 3_600,
            step: 300,
            samples: [
                (-20 * 3_600, 400),
                (-15 * 3_600, 440),
                (-10 * 3_600, 460),
                (-5 * 3_600, 480),
                (0, 1_284),
            ]
        )

        metricService.setMetricQueryHandler { query in
            query.timeRange == .last15Minutes ? breaching15m : lookback24h
        }

        let store = AlertDetailTestFixtures.makeStore(
            initialTimeRange: .last15Minutes,
            metricService: metricService
        )
        await store.load()

        #expect(store.series.value?.currentValue == 1_284)
        #expect(store.series.value?.peakValue == 1_284)
        #expect(store.series.value?.baseline?.value == 450)
        #expect(store.series.value?.baseline?.method == .quietPeriodMedian)
        #expect(store.series.value?.baseline?.label == "24h quiet median")
    }

    @Test("Baseline lookback failure never fails the chart and falls back to in-window quiet median")
    func baselineLookbackFailureKeepsChartLoaded() async {
        let metricService = FakeMetricService()
        metricService.setMetricQueryHandler { query in
            if query.timeRange == .last1Hour {
                return AlertDetailTestFixtures.makeLatencyMetricResult(now: self.now)
            }
            throw ObserveError.serverError(statusCode: 500, message: "Baseline timeout")
        }

        let store = AlertDetailTestFixtures.makeStore(
            initialTimeRange: .last1Hour,
            metricService: metricService
        )
        await store.load()

        #expect(store.series.isLoaded)
        #expect(store.series.value?.currentValue == 1_284)
        #expect(store.series.value?.baseline?.value == 441)
        #expect(store.series.value?.baseline?.label == "1h quiet median")
    }

    @Test("Non-metric log-rate alert loads cleanly without querying MetricService")
    func nonMetricLogRateRuleLoadsWithoutMetricQuery() async {
        let logRateState = AlertState(
            ruleID: "error-log-spike",
            groupKey: "service=checkout-api",
            status: .firing,
            severity: .warning,
            since: now.addingTimeInterval(-120),
            lastEvaluatedAt: now,
            lastValue: 87,
            lastMessage: "Matched 87 logs in 1m (threshold > 50)"
        )
        let alertService = FakeAlertService(response: .success(AlertsSnapshot(states: [logRateState], history: [])))
        let metricService = FakeMetricService()
        let store = AlertDetailTestFixtures.makeStore(
            ruleID: "error-log-spike",
            alertService: alertService,
            metricService: metricService
        )

        await store.load()

        #expect(metricService.fetchMetricsCallCount == 0)
        #expect(store.series.isLoaded)
        #expect(store.series.value?.isMetricBacked == false)
        #expect(store.series.value?.currentValue == 87)
        #expect(store.correlatedLogs.isLoaded)
        #expect(store.correlatedLogs.value?.levelsFilteredToErrors == false)
    }
}
