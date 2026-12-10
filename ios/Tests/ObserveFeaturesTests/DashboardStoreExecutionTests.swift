// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardStore — Fan-Out, Partial Failures, Concurrency Cap, Sparklines, and Discovery")
@MainActor
struct DashboardStoreExecutionTests {
    @Test("Identical canonical requests execute once per generation and fan out to all dependent widgets")
    func deduplicatesFanOutAndSharesAlertAndMetricResults() async {
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 99)
        }
        services.metrics.setMetricDistributionHandler { query in
            MetricDistributionResult(
                name: query.name,
                from: DashboardRuntimeTestFixtures.baseNow.addingTimeInterval(-3600),
                to: DashboardRuntimeTestFixtures.baseNow,
                series: [
                    MetricDistributionSeries(
                        type: .distribution,
                        unit: "ms",
                        count: 10,
                        min: 5,
                        max: 50,
                        relativeAccuracy: 0.01,
                        buckets: [MetricDistributionBucket(lower: 5, upper: 50, count: 10)]
                    )
                ]
            )
        }
        services.alerts.setResponse(.success(DashboardRuntimeTestFixtures.makeAlertSnapshot()))

        let board = DashboardStoreTestBoards.fanOutBoard()
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)
        await store.refresh()

        #expect(services.metrics.fetchMetricsCallCount == 1)
        #expect(services.metrics.fetchMetricDistributionCallCount == 1)
        #expect(services.alerts.fetchAlertsCallCount == 1)
        #expect(services.metrics.fetchMetricNamesCallCount == 0)

        let metric1 = DashboardStoreTestBoards.metricValue(in: store, at: DashboardStoreTestBoards.pos("s1", 0, 0))
        let metric2 = DashboardStoreTestBoards.metricValue(in: store, at: DashboardStoreTestBoards.pos("s1", 0, 1))
        #expect(metric1?.primary == metric2?.primary)
        #expect(metric1?.primary.name == "http.latency_ms")

        if case .loaded(.alerts(_, let filtered, _)) = store.widgetState(
            at: DashboardStoreTestBoards.pos("s1", 1, 1)
        )?.loadState {
            #expect(filtered.map(\.ruleID) == ["payments/high-latency"])
        } else {
            Issue.record("Expected projected alert_list data")
        }
        #expect(store.widgetState(at: DashboardStoreTestBoards.pos("s1", 2, 0)) == .staticWidget)
        if case .loaded(.metricDistribution(let distribution)) = store.widgetState(
            at: DashboardStoreTestBoards.pos("s1", 2, 1)
        )?.loadState {
            #expect(distribution.name == "http.latency_ms")
        } else {
            Issue.record("Expected loaded metricDistribution data for histogram widget")
        }
    }

    @Test("Partial failure shares typed error across dependent widgets while siblings and planner errors stay isolated")
    func isolatesPartialFailuresAndPlannerErrors() async {
        let services = FakeObserveServices()
        let failingError = ObserveError.serverError(statusCode: 503, message: "metrics busy")
        services.metrics.setMetricQueryHandler { query in
            if query.name == "failing.metric" {
                throw failingError
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 12)
        }

        let pFail1 = DashboardStoreTestBoards.pos("s1", 0, 0)
        let pFail2 = DashboardStoreTestBoards.pos("s1", 0, 1)
        let pOk = DashboardStoreTestBoards.pos("s1", 1, 0)
        let pPlanFail = DashboardStoreTestBoards.pos("s1", 1, 1)

        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "partial",
            rows: [
                [
                    DashboardWidget(position: pFail1, kind: .known(.stat), metric: "failing.metric"),
                    DashboardWidget(position: pFail2, kind: .known(.timeseries), metric: "failing.metric"),
                ],
                [
                    DashboardWidget(position: pOk, kind: .known(.stat), metric: "healthy.metric"),
                    DashboardWidget(position: pPlanFail, kind: .known(.stat), query: "missing_query"),
                ],
            ]
        )

        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)
        await store.refresh()

        #expect(services.metrics.fetchMetricsCallCount == 2)
        #expect(store.widgetState(at: pFail1)?.loadState == .failed(failingError))
        #expect(store.widgetState(at: pFail2)?.loadState == .failed(failingError))
        #expect(store.widgetState(at: pOk)?.loadState?.isLoaded == true)
        #expect(store.widgetState(at: pPlanFail) == .planningFailed(.missingNamedQuery(name: "missing_query")))
        #expect(store.refreshError == failingError)
    }

    @Test("Unary concurrency cap never exceeds six simultaneous requests across plan queries and issue sparklines")
    func enforcesSixUnaryRequestConcurrencyCapAcrossPlanAndSparklines() async {
        let services = FakeObserveServices()
        let tracker = DashboardConcurrencyTracker()
        let gate = FakeSuspensionGate()

        services.metrics.setMetricQueryHandler { query in
            tracker.begin()
            defer { tracker.end() }
            try await gate.wait()
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name)
        }
        let groups = (1...8).map { DashboardRuntimeTestFixtures.makeIssueGroup(id: "grp-\($0)") }
        services.issues.setIssuesHandler { _ in
            tracker.begin()
            defer { tracker.end() }
            try await gate.wait()
            return groups
        }
        services.issues.setDetailHandler { req in
            tracker.begin()
            defer { tracker.end() }
            try await gate.wait()
            return DashboardRuntimeTestFixtures.makeIssueDetail(groupID: req.groupID)
        }

        var widgets = (0..<10).map { index in
            DashboardWidget(
                position: DashboardStoreTestBoards.pos("s1", 0, index),
                kind: .known(.stat),
                metric: "metric.\(index)"
            )
        }
        widgets.append(
            DashboardWidget(position: DashboardStoreTestBoards.pos("s1", 0, 10), kind: .known(.issueList), limit: 8)
        )
        let board = DashboardStoreTestBoards.singleSectionBoard(id: "cap", rows: [widgets])
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)

        let task = Task { await store.refresh() }
        await gate.waitUntilArrivals(atLeast: DashboardStore.maxConcurrentUnaryRequests)
        #expect(tracker.current == DashboardStore.maxConcurrentUnaryRequests)

        for _ in 0..<40 {
            gate.releaseNext()
            await Task.yield()
            #expect(tracker.peak <= DashboardStore.maxConcurrentUnaryRequests)
        }
        gate.releaseAll()
        await task.value

        #expect(tracker.peak == DashboardStore.maxConcurrentUnaryRequests)
        #expect(services.metrics.fetchMetricsCallCount == 10)
        #expect(services.issues.fetchIssueDetailCallCount == 8)
    }

    @Test("Issue sparklines coalesce across duplicate group IDs and row-local failures never fail the issue list")
    func coalescesIssueSparklinesAndIsolatesRowFailures() async {
        let services = FakeObserveServices()
        let shared = DashboardRuntimeTestFixtures.makeIssueGroup(id: "shared-grp", eventCount: 50)
        let failing = DashboardRuntimeTestFixtures.makeIssueGroup(id: "failing-grp", eventCount: 40)
        let extra = DashboardRuntimeTestFixtures.makeIssueGroup(id: "extra-grp", eventCount: 10)

        services.issues.setIssuesHandler { $0.level == .error ? [shared, failing] : [shared, extra] }
        services.issues.setDetailHandler { req in
            if req.groupID == "failing-grp" {
                throw ObserveError.serverError(statusCode: 500, message: "detail error")
            }
            return DashboardRuntimeTestFixtures.makeIssueDetail(groupID: req.groupID, eventCount: 4)
        }

        let pos1 = DashboardStoreTestBoards.pos("s1", 0, 0)
        let pos2 = DashboardStoreTestBoards.pos("s1", 0, 1)
        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "issues-board",
            rows: [
                [
                    DashboardWidget(
                        position: pos1, kind: .known(.issueList), level: .error, orderBy: .events, limit: 2),
                    DashboardWidget(position: pos2, kind: .known(.issueList), orderBy: .events, limit: 1),
                ]
            ]
        )

        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)
        await store.refresh()

        #expect(services.issues.fetchIssueDetailCallCount == 2)
        #expect(Set(services.issues.recordedDetailRequests.map(\.groupID)) == Set(["shared-grp", "failing-grp"]))
        #expect(store.widgetState(at: pos1)?.loadState?.isLoaded == true)
        #expect(store.issueSparkline(for: "failing-grp") == .failed)
        #expect(store.issueSparkline(for: "extra-grp") == nil)
        if case .loaded(let series) = store.issueSparkline(for: "shared-grp") {
            #expect(series.totalEventsIn24Hours == 4)
        } else {
            Issue.record("Expected loaded sparkline for shared-grp")
        }
    }

    @Test("Metric discovery coalesces by project, retains last-good on transient failure, and supports widget retry")
    func coalescesMetricDiscoveryAndSupportsPreviousWindowRetry() async {
        let services = FakeObserveServices()
        let failDiscovery = LockedTestBox(false)
        services.metrics.setMetricNamesHandler { project in
            if failDiscovery.value {
                throw ObserveError.unreachable(message: "discovery blip")
            }
            return [
                MetricNameInfo(
                    projectID: project ?? "default",
                    name: "api.latency",
                    type: .distribution,
                    seriesCount: 2,
                    attributes: ["region": ["eu-west", "us-east"]]
                )
            ]
        }
        let queryAttempts = LockedTestBox(0)
        services.metrics.setMetricQueryHandler { query in
            let attempt = queryAttempts.withLock { count in
                count += 1
                return count
            }
            if attempt <= 2 {
                throw ObserveError.unreachable(message: "blip")
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 200)
        }

        services.metrics.setMetricDistributionResponse(.failure(.notFound(message: "Unsupported endpoint")))
        let posStat = DashboardStoreTestBoards.pos("s1", 0, 0)
        let posHist = DashboardStoreTestBoards.pos("s1", 0, 1)
        let board = DashboardStoreTestBoards.discoveryCompareBoard()
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services)
        await store.refresh()
        #expect(services.metrics.fetchMetricNamesCallCount == 1)
        #expect(services.metrics.recordedMetricNameProjects == ["game-prod"])
        #expect(store.widgetState(at: posStat)?.loadState?.isFailed == true)

        await store.retryWidget(at: posHist)
        #expect(store.widgetState(at: posHist) == .placeholder(.serverSupportRequired(.histogram)))

        await store.retryWidget(at: posStat)
        let values = DashboardStoreTestBoards.metricValue(in: store, at: posStat)
        #expect(values?.primary.name == "api.latency")
        #expect(values?.previous != nil)

        // Transient metric discovery failure preserves last-good discovery candidates.
        failDiscovery.value = true
        await store.refresh()
        #expect(store.plan?.selectedVariables["region"] == "us-east")
        #expect(store.metricDiscoveryError != nil)
    }
}
