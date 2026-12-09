// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("AlertDetailStore — Correlations, Partial Failure & Navigation")
@MainActor
struct AlertDetailStoreCorrelationTests {
    private let now = AlertDetailTestFixtures.fixtureNow

    @Test("Slow correlation does not block the chart from loading immediately")
    func slowCorrelationDoesNotBlockChart() async {
        let logsGate = FakeSuspensionGate()
        let logService = FakeLogService(
            response: .success(AlertDetailTestFixtures.makeCorrelatedLogsPage(now: now)),
            delay: .gate(logsGate)
        )
        let store = AlertDetailTestFixtures.makeStore(logService: logService)

        let loadTask = Task { await store.load() }
        await logsGate.waitUntilArrivals(atLeast: 1)
        await AlertDetailTestFixtures.waitUntil { store.series.isLoaded }

        #expect(store.ruleState.isLoaded)
        #expect(store.series.isLoaded)
        #expect(store.series.value?.currentValue == 1_284)
        #expect(store.correlatedLogs.isLoading)

        logsGate.open()
        await loadTask.value

        #expect(store.correlatedLogs.isLoaded)
        #expect(store.correlatedLogs.value?.matchedCount == 3)
    }

    @Test("Partial failure: chart loads cleanly while correlations fail and recover on individual retry")
    func partialFailureAndIndividualCorrelationRetry() async {
        let logService = FakeLogService.failing(with: .serverError(statusCode: 503, message: "Logs unavailable"))
        let traceService = FakeTraceService.failing(with: .unreachable(message: "Traces timed out"))
        let metricService = FakeMetricService(
            metricQueryResponse: .success(AlertDetailTestFixtures.makeLatencyMetricResult(now: now))
        )
        let store = AlertDetailTestFixtures.makeStore(
            metricService: metricService,
            logService: logService,
            traceService: traceService
        )

        await store.load()

        #expect(store.ruleState.isLoaded)
        #expect(store.series.isLoaded)
        #expect(store.series.value?.points.count == 8)
        #expect(store.correlatedIssue.isLoaded)
        #expect(store.correlatedIssue.value??.groupID == "issue-timeout")
        #expect(store.correlatedLogs.isFailed)
        #expect(store.slowestTrace.isFailed)

        let metricCallsBeforeRetry = metricService.fetchMetricsCallCount

        logService.setResponse(.success(AlertDetailTestFixtures.makeCorrelatedLogsPage(now: now, count: 5)))
        await store.retryCorrelatedLogs()

        #expect(store.correlatedLogs.value?.matchedCount == 5)
        #expect(store.slowestTrace.isFailed)
        #expect(metricService.fetchMetricsCallCount == metricCallsBeforeRetry)

        traceService.setTransactionsResponse(
            .success(AlertDetailTestFixtures.makeCorrelatedTransactions(now: now))
        )
        await store.retrySlowestTrace()

        #expect(store.slowestTrace.value??.traceID == "trace-slowest")
        #expect(metricService.fetchMetricsCallCount == metricCallsBeforeRetry)
    }

    @Test("Correlation navigation carries active alert TimeRange into AppRouter destinations")
    func correlationNavigationCarriesActiveTimeRange() async {
        let router = AppRouter()
        let store = AlertDetailTestFixtures.makeStore(
            initialTimeRange: .last1Hour,
            onOpenLogs: { scope in
                router.openScopedLogs(scope)
            },
            onOpenIssue: { groupID, activeRange in
                router.openIssueDetail(groupID: groupID, timeRange: activeRange)
            },
            onOpenTrace: { traceID, activeRange in
                router.openTrace(traceID: traceID, timeRange: activeRange)
            }
        )

        await store.load()
        await store.setTimeRange(.last6Hours)

        store.openCorrelatedLogs()
        #expect(router.selectedTab == .logs)
        #expect(
            router.logsPath.last
                == .scoped(
                    LogScope(
                        timeRange: .last6Hours,
                        levels: [.error, .fatal],
                        service: "checkout-api",
                        environment: "prod"
                    )
                )
        )

        store.openCorrelatedIssue()
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath.last == .issueDetail(groupID: "issue-timeout", timeRange: .last6Hours))

        store.openSlowestTrace()
        #expect(router.selectedTab == .traces)
        #expect(router.tracesPath.last == .traceDetail(traceID: "trace-slowest", timeRange: .last6Hours))
    }

    @Test("Unauthorized error notifies re-enrollment callback")
    func unauthorizedNotifiesReenrollment() async {
        var reenrollmentErrors: [ObserveError] = []
        let alertService = FakeAlertService.failing(with: .unauthorized(statusCode: 401, message: "Revoked"))
        let store = AlertDetailTestFixtures.makeStore(
            alertService: alertService,
            onReenrollmentRequired: { error in
                reenrollmentErrors.append(error)
            }
        )

        await store.load()

        #expect(store.ruleState.isFailed)
        #expect(reenrollmentErrors == [.unauthorized(statusCode: 401, message: "Revoked")])
    }

    @Test("Disappearing mid-load and reappearing resumes incomplete sections without stranding loading")
    func disappearMidLoadAndReappearResumesIncompleteSections() async {
        let logsGate = FakeSuspensionGate()
        let logService = FakeLogService(
            response: .success(AlertDetailTestFixtures.makeCorrelatedLogsPage(now: now, count: 4)),
            delay: .gate(logsGate)
        )
        let metricService = FakeMetricService(
            metricQueryResponse: .success(AlertDetailTestFixtures.makeLatencyMetricResult(now: now))
        )
        let store = AlertDetailTestFixtures.makeStore(
            metricService: metricService,
            logService: logService
        )

        store.onAppear()
        await logsGate.waitUntilArrivals(atLeast: 1)
        await AlertDetailTestFixtures.waitUntil {
            store.series.value?.baseline?.lookbackLabel == "24h"
        }

        #expect(store.series.isLoaded)
        #expect(store.correlatedLogs.isLoading)

        let metricCallsBeforeDisappear = metricService.fetchMetricsCallCount
        #expect(metricCallsBeforeDisappear == 2)
        store.onDisappear()

        logsGate.open()
        store.onAppear()

        await AlertDetailTestFixtures.waitUntil { store.correlatedLogs.isLoaded }

        #expect(store.correlatedLogs.value?.matchedCount == 4)
        #expect(metricService.fetchMetricsCallCount == metricCallsBeforeDisappear)
    }

    @Test("Disappearing cancels an in-flight baseline fetch and reappearing does not refetch loaded series")
    func disappearCancelsInFlightBaselineAndReappearDoesNotRefetchLoadedSeries() async {
        let logsGate = FakeSuspensionGate()
        let baselineGate = FakeSuspensionGate()
        let logService = FakeLogService(
            response: .success(AlertDetailTestFixtures.makeCorrelatedLogsPage(now: now, count: 4)),
            delay: .gate(logsGate)
        )
        let metricResult = AlertDetailTestFixtures.makeLatencyMetricResult(now: now)
        let metricService = FakeMetricService()
        metricService.setMetricQueryHandler { query in
            if query.timeRange != .last1Hour {
                try await baselineGate.wait()
            }
            return metricResult
        }
        let store = AlertDetailTestFixtures.makeStore(
            metricService: metricService,
            logService: logService
        )

        store.onAppear()
        await logsGate.waitUntilArrivals(atLeast: 1)
        await baselineGate.waitUntilArrivals(atLeast: 1)
        await AlertDetailTestFixtures.waitUntil { store.series.isLoaded }

        #expect(store.series.value?.baseline?.lookbackLabel == "1h")
        #expect(baselineGate.waitingCount == 1)
        #expect(store.correlatedLogs.isLoading)

        let metricCallsBeforeDisappear = metricService.fetchMetricsCallCount
        #expect(metricCallsBeforeDisappear == 2)

        store.onDisappear()
        await AlertDetailTestFixtures.waitUntil { baselineGate.waitingCount == 0 }
        #expect(baselineGate.waitingCount == 0)

        logsGate.open()
        store.onAppear()
        await AlertDetailTestFixtures.waitUntil { store.correlatedLogs.isLoaded }

        #expect(store.correlatedLogs.value?.matchedCount == 4)
        #expect(store.series.value?.baseline?.lookbackLabel == "1h")
        #expect(metricService.fetchMetricsCallCount == metricCallsBeforeDisappear)
    }
}
