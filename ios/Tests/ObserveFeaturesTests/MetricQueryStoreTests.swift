// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

private final class MetricTestSignal: @unchecked Sendable {
    private let lock = NSLock()
    private var signaled = false
    private var continuations: [CheckedContinuation<Void, Never>] = []

    func signal() {
        let toResume: [CheckedContinuation<Void, Never>]
        lock.lock()
        signaled = true
        toResume = continuations
        continuations.removeAll()
        lock.unlock()
        for continuation in toResume {
            continuation.resume()
        }
    }

    func wait() async {
        await withCheckedContinuation { continuation in
            lock.lock()
            if signaled {
                lock.unlock()
                continuation.resume()
            } else {
                continuations.append(continuation)
                lock.unlock()
            }
        }
    }
}

private enum MetricStoreTestFixtures {
    static let referenceDate = Date(timeIntervalSince1970: 1_765_200_000)

    static let latencyMetric = MetricNameInfo(
        projectID: "proj-1",
        name: "api.latency",
        type: .distribution,
        unit: "millisecond",
        seriesCount: 18,
        attributes: [
            "env": ["prod", "staging"],
            "service": ["checkout-api", "search-api", "web-bff"],
        ]
    )

    static let requestsCounter = MetricNameInfo(
        projectID: "proj-1",
        name: "http.requests",
        type: .counter,
        unit: nil,
        seriesCount: 12,
        attributes: [
            "env": ["prod", "staging"],
            "status": ["200", "500"],
        ]
    )

    static let playersGauge = MetricNameInfo(
        projectID: "proj-1",
        name: "game.players",
        type: .gauge,
        unit: "count",
        seriesCount: 4,
        attributes: [
            "region": ["us-east", "eu-west"]
        ]
    )

    static let allMetrics: [MetricNameInfo] = [
        latencyMetric,
        playersGauge,
        requestsCounter,
    ]

    static func makeResult(
        name: String = "api.latency",
        aggregation: MetricAggregation = .p99,
        unit: String? = "millisecond",
        seriesCount: Int = 2
    ) -> MetricQueryResult {
        let from = referenceDate.addingTimeInterval(-3_600)
        let to = referenceDate
        let services = ["checkout-api", "search-api", "web-bff"]
        let series = (0..<seriesCount).map { index in
            let serviceName = services[index % services.count]
            let startValue = Double(300 + index * 100)
            let endValue = Double(600 + index * 200)
            return MetricSeries(
                name: name,
                type: .distribution,
                unit: unit,
                labels: ["service": serviceName],
                points: [
                    MetricPoint(timestamp: from, values: [aggregation.rawValue: startValue], count: 10),
                    MetricPoint(timestamp: to, values: [aggregation.rawValue: endValue], count: 10),
                ],
                summary: [aggregation.rawValue: endValue]
            )
        }
        return MetricQueryResult(
            name: name,
            from: from,
            to: to,
            step: 60,
            series: series
        )
    }
}

@Suite("MetricQueryStore Discovery, Query Builder, Cancellation & Errors")
struct MetricQueryStoreTests {
    @Test("All projects survives discovery, explicit project changes, and refresh")
    @MainActor
    func projectSelection() async {
        let first = MetricStoreTestFixtures.playersGauge
        let second = MetricNameInfo(
            projectID: "proj-2", name: first.name, type: first.type, seriesCount: 1,
            attributes: ["region": ["us-east", "us-west"], "host": ["server"]]
        )
        let service = FakeMetricService(
            metricNamesResponse: .success([first, second]),
            metricQueryResponse: .success(MetricStoreTestFixtures.makeResult())
        )
        let store = MetricQueryStore(metricService: service)
        await store.loadIfNeeded()
        #expect(store.query.project == nil)
        await store.selectMetric(second)
        #expect(store.query.project == second.projectID)
        await store.addGroupBy("region")
        await store.selectProject(first.projectID)
        #expect(store.availableAttributes == first.attributes)
        #expect(store.selectedSeriesCount == first.seriesCount)
        #expect(store.makeAlertRuleDraft()?.project == first.projectID)
        await store.selectProject(nil)
        await store.refresh()
        #expect(store.query.project == nil)
        #expect(store.query.groupBy == ["region"])
        #expect(store.availableAttributes["region"] == ["eu-west", "us-east", "us-west"])
        #expect(store.availableAttributes["host"] == ["server"])
        #expect(store.selectedSeriesCount == first.seriesCount + second.seriesCount)
        #expect(store.makeAlertRuleDraft() == nil)
        #expect(service.recordedMetricQueries.map(\.project) == [nil, "proj-2", "proj-2", "proj-1", nil, nil])
    }

    @Test("Loads metric names, computes summary, searches by name/type/unit, and auto-selects first metric")
    @MainActor
    func loadsAndSearchesMetricNames() async {
        let fakeService = FakeMetricService(
            metricNamesResponse: .success(MetricStoreTestFixtures.allMetrics),
            metricQueryResponse: .success(MetricStoreTestFixtures.makeResult())
        )
        let store = MetricQueryStore(
            metricService: fakeService,
            now: { MetricStoreTestFixtures.referenceDate }
        )

        await store.loadIfNeeded()

        #expect(store.allMetricNames.count == 3)
        #expect(store.totalMetricNameCount == 3)
        #expect(store.totalSeriesCount == 34)
        #expect(store.discoverySummaryText == "34 series across 3 metric names")
        #expect(store.query.metricName == "api.latency")
        #expect(store.query.aggregations == [.p99])
        #expect(store.selectedMetricInfo == MetricStoreTestFixtures.latencyMetric)
        #expect(fakeService.fetchMetricsCallCount == 1)

        // Search by name
        store.metricSearchText = "players"
        #expect(store.filteredMetricNames.map(\.name) == ["game.players"])

        // Search by type
        store.metricSearchText = "counter"
        #expect(store.filteredMetricNames.map(\.name) == ["http.requests"])

        // Search by unit
        store.metricSearchText = "millisecond"
        #expect(store.filteredMetricNames.map(\.name) == ["api.latency"])

        // Clear search
        store.metricSearchText = ""
        #expect(store.filteredMetricNames.count == 3)
    }

    @Test("Gates aggregations by metric type and prunes incompatible selections when switching metrics")
    @MainActor
    func gatesAggregationsOnMetricType() async {
        let fakeService = FakeMetricService(
            metricNamesResponse: .success(MetricStoreTestFixtures.allMetrics),
            metricQueryResponse: .success(MetricStoreTestFixtures.makeResult())
        )
        let store = MetricQueryStore(metricService: fakeService)
        await store.loadIfNeeded()

        // Distribution allows percentiles and avg/min/max/count, not rate or sum.
        #expect(store.supportedAggregations.contains(.p99))
        #expect(store.supportedAggregations.contains(.p50))
        #expect(!store.supportedAggregations.contains(.rate))
        #expect(!store.supportedAggregations.contains(.sum))

        await store.toggleAggregation(.p50)
        #expect(store.query.aggregations == [.p99, .p50])

        // Unsupported aggregation for distribution is ignored without querying.
        let callsBeforeIgnored = fakeService.fetchMetricsCallCount
        await store.toggleAggregation(.rate)
        #expect(store.query.aggregations == [.p99, .p50])
        #expect(fakeService.fetchMetricsCallCount == callsBeforeIgnored)

        // Switch to counter: p99 & p50 are pruned and default .rate is chosen.
        await store.selectMetric(MetricStoreTestFixtures.requestsCounter)
        #expect(store.query.metricName == "http.requests")
        #expect(store.query.aggregations == [.rate])
        #expect(store.supportedAggregations == [.rate, .sum, .count])
        #expect(fakeService.recordedMetricQueries.last?.aggregations == [.rate])

        // Cannot deselect the final remaining aggregation.
        let callsBeforeSingleToggle = fakeService.fetchMetricsCallCount
        await store.toggleAggregation(.rate)
        #expect(store.query.aggregations == [.rate])
        #expect(fakeService.fetchMetricsCallCount == callsBeforeSingleToggle)

        // Switch to gauge: .rate is pruned and .avg is chosen; percentiles remain blocked.
        await store.selectMetric(MetricStoreTestFixtures.playersGauge)
        #expect(store.query.aggregations == [.avg])
        #expect(store.supportedAggregations == [.avg, .last, .min, .max, .count])
        await store.toggleAggregation(.p99)
        #expect(store.query.aggregations == [.avg])
        await store.toggleAggregation(.last)
        #expect(store.query.aggregations == [.avg, .last])
    }

    @Test("Group-by, where (from reported attributes), top-k, time range, and step mutate query and service requests")
    @MainActor
    func queryControlsMutateQueryAndEmitExpectedRequests() async {
        let fakeService = FakeMetricService(
            metricNamesResponse: .success(MetricStoreTestFixtures.allMetrics),
            metricQueryResponse: .success(MetricStoreTestFixtures.makeResult())
        )
        let store = MetricQueryStore(metricService: fakeService)
        await store.loadIfNeeded()

        // Group-by accepts reported attribute key and ignores unreported key.
        await store.addGroupBy("nonexistent")
        #expect(store.query.groupBy.isEmpty)

        await store.addGroupBy("service")
        #expect(store.query.groupBy == ["service"])
        #expect(fakeService.recordedMetricQueries.last?.groupBy == ["service"])
        #expect(!store.availableGroupByKeys.contains("service"))

        // Where filter accepts reported key/value and rejects unreported values.
        await store.setWhereFilter(key: "env", value: "unknown-env")
        #expect(store.query.whereFilters.isEmpty)

        await store.setWhereFilter(key: "env", value: "prod")
        #expect(store.query.whereFilters == ["env": "prod"])
        #expect(fakeService.recordedMetricQueries.last?.whereFilters == ["env": "prod"])

        // Top-k control
        await store.setTopK(5)
        #expect(store.query.topK == 5)
        #expect(fakeService.recordedMetricQueries.last?.top == 5)

        // Default step vs explicit override (with clamping below minimumStep)
        #expect(store.query.isUsingDefaultStep)
        #expect(fakeService.recordedMetricQueries.last?.step == nil)

        await store.setStepOverride(5)
        #expect(store.query.stepOverride == TimeRange.minimumStep)
        #expect(fakeService.recordedMetricQueries.last?.step == TimeRange.minimumStep)

        await store.setStepOverride(300)
        #expect(store.query.stepOverride == 300)
        #expect(store.query.effectiveStepLabel == "5m")
        #expect(fakeService.recordedMetricQueries.last?.step == 300)

        await store.setStepOverride(nil)
        #expect(store.query.isUsingDefaultStep)
        #expect(fakeService.recordedMetricQueries.last?.step == nil)

        // Time range update
        await store.setTimeRange(.last6Hours)
        #expect(store.query.timeRange == .last6Hours)
        #expect(fakeService.recordedMetricQueries.last?.timeRange == .last6Hours)

        // Switching to a metric without "service" prunes invalid groupBy while keeping shared "env=prod".
        await store.selectMetric(MetricStoreTestFixtures.requestsCounter)
        #expect(store.query.groupBy.isEmpty)
        #expect(store.query.whereFilters == ["env": "prod"])

        // Removing where filter
        await store.removeWhereFilter(forKey: "env")
        #expect(store.query.whereFilters.isEmpty)
    }

    @Test("Stale in-flight queries are cancelled when controls change and never overwrite newer results")
    @MainActor
    func cancelsStaleInFlightQueries() async {
        let firstStarted = MetricTestSignal()
        let firstRelease = MetricTestSignal()
        let staleResult = MetricStoreTestFixtures.makeResult(name: "api.latency", aggregation: .p99, seriesCount: 1)
        let freshResult = MetricStoreTestFixtures.makeResult(name: "api.latency", aggregation: .p50, seriesCount: 3)

        let fakeService = FakeMetricService(
            metricNamesResponse: .success(MetricStoreTestFixtures.allMetrics)
        )
        fakeService.setMetricQueryHandler { query in
            if query.aggregations == [.p99] {
                firstStarted.signal()
                try await withTaskCancellationHandler {
                    await firstRelease.wait()
                    return staleResult
                } onCancel: {
                    firstRelease.signal()
                }
            }
            return freshResult
        }

        let store = MetricQueryStore(metricService: fakeService)
        let initialTask = Task { await store.loadIfNeeded() }
        await firstStarted.wait()

        // Mutate aggregation while the first query is still suspended.
        await store.setAggregations([.p50])
        firstRelease.signal()
        await initialTask.value

        #expect(store.query.aggregations == [.p50])
        #expect(store.queryResult == .loaded(freshResult))
    }

    @Test("Handles empty discovery, empty query results, failures, retry recovery, and re-enrolment")
    @MainActor
    func handlesEmptyResultsFailuresAndRetry() async {
        // 1. Empty discovery
        let emptyService = FakeMetricService(metricNamesResponse: .success([]))
        let emptyStore = MetricQueryStore(metricService: emptyService)
        await emptyStore.loadIfNeeded()
        #expect(emptyStore.allMetricNames.isEmpty)
        #expect(emptyStore.queryResult == .idle)
        #expect(emptyService.fetchMetricsCallCount == 0)

        // 2. Discovery failure -> retry recovery
        let failingDiscovery = FakeMetricService.failing(with: .unreachable(message: "offline"))
        let recoveryStore = MetricQueryStore(metricService: failingDiscovery)
        await recoveryStore.loadIfNeeded()
        #expect(recoveryStore.metricNames.isFailed)

        failingDiscovery.setMetricNamesResponse(.success(MetricStoreTestFixtures.allMetrics))
        failingDiscovery.setMetricQueryResponse(.failure(.serverError(statusCode: 503, message: "busy")))
        await recoveryStore.retryMetricNames()
        #expect(recoveryStore.metricNames.isLoaded)
        #expect(recoveryStore.queryResult == .failed(.serverError(statusCode: 503, message: "busy")))

        // 3. Query failure -> retry recovery -> empty series
        let emptySeriesResult = MetricQueryResult(
            name: "api.latency",
            from: MetricStoreTestFixtures.referenceDate.addingTimeInterval(-3_600),
            to: MetricStoreTestFixtures.referenceDate,
            step: 60,
            series: []
        )
        failingDiscovery.setMetricQueryResponse(.success(emptySeriesResult))
        await recoveryStore.retryQuery()
        #expect(recoveryStore.queryResult == .loaded(emptySeriesResult))
        #expect(recoveryStore.chartPresentation?.isEmpty == true)

        // 4. Re-enrolment callback triggered on unauthorized error
        var capturedReenrollError: ObserveError?
        let revokedService = FakeMetricService.failing(
            with: .unauthorized(statusCode: 401, message: "revoked")
        )
        let revokedStore = MetricQueryStore(
            metricService: revokedService,
            onReenrollmentRequired: { error in
                capturedReenrollError = error
            }
        )
        await revokedStore.loadIfNeeded()
        #expect(capturedReenrollError == .unauthorized(statusCode: 401, message: "revoked"))
    }
}
