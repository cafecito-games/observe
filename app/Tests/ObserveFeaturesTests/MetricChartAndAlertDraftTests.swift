// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Metric Chart Presentation & Alert Creation")
struct MetricChartAndAlertDraftTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_765_200_000)

    private static func makeLatencyResult() -> MetricQueryResult {
        let from = referenceDate.addingTimeInterval(-3_600)
        let mid = referenceDate.addingTimeInterval(-1_800)
        let to = referenceDate

        return MetricQueryResult(
            name: "api.latency",
            from: from,
            to: to,
            step: 60,
            series: [
                MetricSeries(
                    name: "api.latency",
                    type: .distribution,
                    unit: "millisecond",
                    labels: ["service": "checkout-api"],
                    points: [
                        MetricPoint(timestamp: from, values: ["p99": 440], count: 12),
                        MetricPoint(timestamp: mid, values: ["p99": 810], count: 12),
                        MetricPoint(timestamp: to, values: ["p99": 1_284], count: 12),
                    ],
                    summary: ["p99": 1_284]
                ),
                MetricSeries(
                    name: "api.latency",
                    type: .distribution,
                    unit: "millisecond",
                    labels: ["service": "search-api"],
                    points: [
                        MetricPoint(timestamp: from, values: ["p99": 520], count: 12),
                        MetricPoint(timestamp: to, values: ["p99": 531], count: 12),
                    ],
                    summary: ["p99": 531]
                ),
                MetricSeries(
                    name: "api.latency",
                    type: .distribution,
                    unit: "millisecond",
                    labels: ["service": "web-bff"],
                    points: [
                        MetricPoint(timestamp: from, values: ["p99": 306], count: 12),
                        MetricPoint(timestamp: to, values: ["p99": 303], count: 12),
                    ],
                    summary: ["p99": 303]
                ),
            ]
        )
    }

    private static func makeTickDraftFixtures() -> (MetricNameInfo, MetricQueryResult) {
        let metric = MetricNameInfo(
            projectID: "game-server",
            name: "game.tick.duration_ms",
            type: .distribution,
            unit: "millisecond",
            seriesCount: 4,
            attributes: [
                "env": ["prod"],
                "server_id": ["node-1", "node-2"],
                "service": ["gameserver"],
            ]
        )
        let result = MetricQueryResult(
            name: "game.tick.duration_ms",
            from: referenceDate.addingTimeInterval(-7 * 86_400),
            to: referenceDate,
            step: 3_600,
            series: [
                MetricSeries(
                    name: "game.tick.duration_ms",
                    type: .distribution,
                    unit: "millisecond",
                    labels: ["server_id": "node-1"],
                    points: [
                        MetricPoint(timestamp: referenceDate, values: ["p99": 40], count: 20)
                    ],
                    summary: ["p99": 40]
                )
            ]
        )
        return (metric, result)
    }

    @Test("Builds multi-series ObserveChart lines with distinct stroke patterns, summary values, and change deltas")
    func buildsMultiSeriesChartWithLegendSummaryAndDelta() {
        let query = MetricExplorerQuery(
            project: "proj-1",
            metricName: "api.latency",
            aggregations: [.p99],
            groupBy: ["service"],
            timeRange: .last1Hour
        )
        let presentation = MetricChartPresentationBuilder.build(
            from: Self.makeLatencyResult(),
            query: query
        )

        #expect(!presentation.isEmpty)
        #expect(presentation.unit == .milliseconds)
        #expect(presentation.chartSeries.count == 3)
        #expect(presentation.chartSeries[0].strokePattern == .solid)
        #expect(presentation.chartSeries[1].strokePattern == .dashed)
        #expect(presentation.chartSeries[2].strokePattern == .dotted)

        let checkout = presentation.seriesSummaries[0]
        #expect(checkout.label == "checkout-api")
        #expect(checkout.summaryValue == 1_284)
        #expect(checkout.delta?.label == "+192%")
        #expect(checkout.delta?.severity == .critical)

        let search = presentation.seriesSummaries[1]
        #expect(search.label == "search-api")
        #expect(search.summaryValue == 531)
        #expect(search.delta?.label == "+2%")
        #expect(search.delta?.severity == .neutral)

        let web = presentation.seriesSummaries[2]
        #expect(web.label == "web-bff")
        #expect(web.summaryValue == 303)
        #expect(web.delta?.label == "−1%")
        #expect(web.delta?.severity == .neutral)
    }

    @Test("Handles multi-aggregation plots, counter rate unit inference, and zero-baseline deltas")
    func handlesMultiAggregationAndCounterRateUnits() {
        let from = Self.referenceDate.addingTimeInterval(-900)
        let to = Self.referenceDate
        let counterResult = MetricQueryResult(
            name: "http.requests",
            from: from,
            to: to,
            step: 10,
            series: [
                MetricSeries(
                    name: "http.requests",
                    type: .counter,
                    unit: nil,
                    labels: ["service": "api", "status": "500"],
                    points: [
                        MetricPoint(timestamp: from, values: ["rate": 0, "sum": 0], count: 1),
                        MetricPoint(timestamp: to, values: ["rate": 4.5, "sum": 45], count: 1),
                    ],
                    summary: [:]
                )
            ]
        )

        let rateOnlyQuery = MetricExplorerQuery(
            metricName: "http.requests",
            aggregations: [.rate],
            groupBy: ["service", "status"],
            timeRange: .last15Minutes
        )
        let ratePresentation = MetricChartPresentationBuilder.build(
            from: counterResult,
            query: rateOnlyQuery
        )
        #expect(ratePresentation.unit == .perSecond)
        #expect(ratePresentation.seriesSummaries[0].label == "service=api, status=500")
        #expect(ratePresentation.seriesSummaries[0].summaryValue == 4.5)
        #expect(ratePresentation.seriesSummaries[0].delta?.label == "+4.5/s")

        let multiAggQuery = MetricExplorerQuery(
            metricName: "http.requests",
            aggregations: [.rate, .sum],
            groupBy: ["service", "status"],
            timeRange: .last15Minutes
        )
        let multiPresentation = MetricChartPresentationBuilder.build(
            from: counterResult,
            query: multiAggQuery
        )
        #expect(multiPresentation.chartSeries.count == 2)
        #expect(multiPresentation.seriesSummaries[0].label == "service=api, status=500 (rate)")
        #expect(multiPresentation.seriesSummaries[1].label == "service=api, status=500 (sum)")
    }

    @Test("Count-only queries on unit-bearing metrics use dimensionless count units in chart, summary, and delta")
    func usesCountUnitForCountAggregationOnUnitBearingMetric() {
        let from = Self.referenceDate.addingTimeInterval(-3_600)
        let to = Self.referenceDate
        let latencyCountResult = MetricQueryResult(
            name: "api.latency",
            from: from,
            to: to,
            step: 60,
            series: [
                MetricSeries(
                    name: "api.latency",
                    type: .distribution,
                    unit: "millisecond",
                    labels: ["service": "checkout-api"],
                    points: [
                        MetricPoint(timestamp: from, values: ["count": 0], count: 0),
                        MetricPoint(timestamp: to, values: ["count": 20], count: 20),
                    ],
                    summary: ["count": 20]
                )
            ]
        )

        let query = MetricExplorerQuery(
            metricName: "api.latency",
            aggregations: [.count],
            groupBy: ["service"],
            timeRange: .last1Hour
        )
        let presentation = MetricChartPresentationBuilder.build(
            from: latencyCountResult,
            query: query
        )

        #expect(presentation.unit == .count)
        #expect(presentation.seriesSummaries.count == 1)
        #expect(presentation.seriesSummaries[0].formattedSummaryValue == "20")
        #expect(presentation.seriesSummaries[0].delta?.label == "+20")
    }

    @Test(
        "Alert on this composes a typed creation request from the canonical query and performs zero network calls")
    @MainActor
    func alertDraftCarriesCanonicalQueryIntoCreationRequest() async throws {
        let (metric, result) = Self.makeTickDraftFixtures()
        let fakeService = FakeMetricService(
            metricNamesResponse: .success([metric]),
            metricQueryResponse: .success(result)
        )
        let store = MetricQueryStore(metricService: fakeService, now: { Self.referenceDate })

        await store.loadIfNeeded()
        await store.addGroupBy("server_id")
        await store.setWhereFilter(key: "service", value: "gameserver")
        await store.setWhereFilter(key: "env", value: "prod")
        await store.setTimeRange(.last7Days)

        let queryCallsBeforeDraft = fakeService.fetchMetricsCallCount
        let nameCallsBeforeDraft = fakeService.fetchMetricNamesCallCount
        let draft = try #require(store.makeAlertRuleDraft())

        #expect(fakeService.fetchMetricsCallCount == queryCallsBeforeDraft)
        #expect(fakeService.fetchMetricNamesCallCount == nameCallsBeforeDraft)
        #expect(draft.query == store.query)
        #expect(draft.project == "game-server")
        #expect(draft.ruleID == "game-tick-duration_ms-p99")
        #expect(draft.aggregation == .p99)
        #expect(draft.windowDuration == "5m")
        #expect(draft.threshold == 50)

        let request = try #require(draft.makeRequest(notificationDestination: "default"))
        #expect(request.ruleSetName == "game-server")
        #expect(request.ruleID == "game-tick-duration_ms-p99")
        #expect(request.project == "game-server")
        #expect(request.metric == "game.tick.duration_ms")
        #expect(request.aggregation == "p99")
        #expect(request.windowSeconds == 300)
        #expect(request.filters == ["env": "prod", "service": "gameserver"])
        #expect(request.groupBy == ["server_id"])
        #expect(request.comparisonOperator == ">")
        #expect(request.threshold == 50)
        #expect(request.forSeconds == 120)
        #expect(request.repeatIntervalSeconds == 1_800)
        #expect(request.notificationDestination == "default")
        #expect(request.notifyResolved)
        #expect(request.severity == .warning)
    }
}
