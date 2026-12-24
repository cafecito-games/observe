// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

internal enum ScatterPresentationTestFixtures {
    static let baseStart = Date(timeIntervalSince1970: 1_770_000_000)
    static let baseEnd = Date(timeIntervalSince1970: 1_770_003_600)

    static func makeDocument(
        xUnit: String? = "bytes",
        yUnit: String? = "ms",
        maxPoints: Int? = nil
    ) -> (DashboardDocument, DashboardWidget) {
        let position = DashboardWidgetPosition(sectionID: "correlation", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.scatter),
            title: "Request size vs p99 latency",
            step: "1m",
            xQuery: "request_size",
            yQuery: "request_latency",
            xLabel: "Request size",
            yLabel: "p99 latency",
            xUnit: xUnit,
            yUnit: yUnit,
            maxPoints: maxPoints
        )
        let document = DashboardDocument(
            version: 1,
            dashboard: "payload-vs-latency",
            title: "Payload vs latency",
            project: "checkout-api",
            range: "1h",
            queries: [
                "request_size": DashboardNamedQuery(
                    metric: "http.request.size_bytes",
                    groupBy: ["service"],
                    aggregation: .avg
                ),
                "request_latency": DashboardNamedQuery(
                    metric: "http.server.duration_ms",
                    groupBy: ["service"],
                    aggregation: .p99
                ),
            ],
            sections: [
                DashboardSection(
                    id: "correlation",
                    title: "Correlation",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
                )
            ]
        )
        return (document, widget)
    }

    static func makeSeries(
        name: String,
        unit: String? = nil,
        labels: [String: String],
        agg: String,
        samples: [(offset: TimeInterval, value: Double)]
    ) -> MetricSeries {
        MetricSeries(
            name: name,
            type: .distribution,
            unit: unit,
            labels: labels,
            points: samples.map { sample in
                MetricPoint(
                    timestamp: baseStart.addingTimeInterval(sample.offset),
                    values: [agg: sample.value],
                    count: 10
                )
            }
        )
    }

    static func makeResult(
        name: String,
        from: Date = baseStart,
        to: Date = baseEnd,
        step: TimeInterval = 60,
        series: [MetricSeries]
    ) -> MetricQueryResult {
        MetricQueryResult(name: name, from: from, to: to, step: step, series: series)
    }

    static func reversed(_ series: MetricSeries) -> MetricSeries {
        MetricSeries(
            name: series.name,
            type: series.type,
            unit: series.unit,
            labels: series.labels,
            points: Array(series.points.reversed())
        )
    }
}

@Suite("ScatterWidgetPresentationBuilder — Pairing & Capping")
struct ScatterWidgetPresentationTests {
    private typealias Fixtures = ScatterPresentationTestFixtures

    @Test("Shuffled series and point arrays across two services produce identical tuples, colors, and symbols")
    func shuffledInputsProduceIdenticalPlottedModel() {
        let (document, widget) = Fixtures.makeDocument()
        let checkoutX = Fixtures.makeSeries(
            name: "http.request.size_bytes", labels: ["service": "checkout"], agg: "avg",
            samples: [(0, 1_024), (60, 2_048), (120, 4_096)]
        )
        let paymentsX = Fixtures.makeSeries(
            name: "http.request.size_bytes", labels: ["service": "payments"], agg: "avg",
            samples: [(0, 512), (60, 1_536)]
        )
        let checkoutY = Fixtures.makeSeries(
            name: "http.server.duration_ms", labels: ["service": "checkout"], agg: "p99",
            samples: [(0, 32.0), (60, 64.0), (120, 128.0)]
        )
        let paymentsY = Fixtures.makeSeries(
            name: "http.server.duration_ms", labels: ["service": "payments"], agg: "p99",
            samples: [(0, 18.0), (60, 44.0)]
        )

        let baseline = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(
                x: Fixtures.makeResult(name: "http.request.size_bytes", series: [checkoutX, paymentsX]),
                y: Fixtures.makeResult(name: "http.server.duration_ms", series: [checkoutY, paymentsY])
            )
        )
        let shuffled = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(
                x: Fixtures.makeResult(
                    name: "http.request.size_bytes", series: [paymentsX, Fixtures.reversed(checkoutX)]),
                y: Fixtures.makeResult(
                    name: "http.server.duration_ms", series: [Fixtures.reversed(paymentsY), checkoutY])
            )
        )

        #expect(baseline == shuffled)
        guard case .loaded(let model) = baseline else {
            Issue.record("Expected loaded scatter presentation, got \(baseline)")
            return
        }
        #expect(model.chartModel.points.count == 5 && model.chartModel.droppedPairsNotice == nil)
        #expect(model.chartModel.groups.map(\.label) == ["service=checkout", "service=payments"])
        #expect(model.chartModel.groups.map(\.symbol) == [.circle, .square])
        #expect(model.chartModel.groups.map(\.colorIndex) == [0, 1])
    }

    @Test("Excludes unpaired X-only and Y-only buckets without index-pairing or zero-filling")
    func excludesAndCountsUnpairedBuckets() {
        let (document, widget) = Fixtures.makeDocument()
        let xResult = Fixtures.makeResult(
            name: "http.request.size_bytes",
            series: [
                Fixtures.makeSeries(
                    name: "http.request.size_bytes",
                    labels: ["service": "checkout"],
                    agg: "avg",
                    samples: [(0, 100), (60, 200)]
                )
            ]
        )
        let yResult = Fixtures.makeResult(
            name: "http.server.duration_ms",
            series: [
                Fixtures.makeSeries(
                    name: "http.server.duration_ms",
                    labels: ["service": "checkout"],
                    agg: "p99",
                    samples: [(60, 50), (120, 75)]
                )
            ]
        )

        let outcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: yResult)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded scatter presentation, got \(outcome)")
            return
        }
        #expect(model.chartModel.points.count == 1)
        #expect(model.chartModel.points[0].timestamp == Fixtures.baseStart.addingTimeInterval(60))
        #expect(model.chartModel.points[0].xValue == 200 && model.chartModel.points[0].yValue == 50)
        #expect(model.chartModel.unpairedXCount == 1 && model.chartModel.unpairedYCount == 1)
        #expect(model.chartModel.droppedPairsNotice?.contains("2 unpaired buckets excluded") == true)
    }

    @Test("All-unpaired buckets return empty No paired points outcome")
    func allUnpairedReturnsEmpty() {
        let (document, widget) = Fixtures.makeDocument()
        let xResult = Fixtures.makeResult(
            name: "http.request.size_bytes",
            series: [
                Fixtures.makeSeries(
                    name: "x",
                    labels: ["service": "checkout"],
                    agg: "avg",
                    samples: [(0, 100)]
                )
            ]
        )
        let yResult = Fixtures.makeResult(
            name: "http.server.duration_ms",
            series: [
                Fixtures.makeSeries(
                    name: "y",
                    labels: ["service": "payments"],
                    agg: "p99",
                    samples: [(60, 50)]
                )
            ]
        )

        let outcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: yResult)
        )
        guard case .empty(let title, let subtitle) = outcome else {
            Issue.record("Expected .empty, got \(outcome)")
            return
        }
        #expect(title == "No paired points")
        #expect(subtitle.contains("1 X-only") && subtitle.contains("1 Y-only"))
    }

    @Test("Deterministic max_points cap retains newest pairs tie-broken by canonical group key")
    func deterministicMaxPointsCapRetainsNewestWithGroupTieBreak() {
        let (document, widget) = Fixtures.makeDocument(maxPoints: 2)
        let xResult = Fixtures.makeResult(
            name: "http.request.size_bytes",
            series: [
                Fixtures.makeSeries(name: "x", labels: ["service": "zeta"], agg: "avg", samples: [(0, 10), (60, 20)]),
                Fixtures.makeSeries(name: "x", labels: ["service": "alpha"], agg: "avg", samples: [(60, 30)]),
                Fixtures.makeSeries(name: "x", labels: ["service": "beta"], agg: "avg", samples: [(60, 40)]),
            ]
        )
        let yResult = Fixtures.makeResult(
            name: "http.server.duration_ms",
            series: [
                Fixtures.makeSeries(name: "y", labels: ["service": "zeta"], agg: "p99", samples: [(0, 1), (60, 2)]),
                Fixtures.makeSeries(name: "y", labels: ["service": "alpha"], agg: "p99", samples: [(60, 3)]),
                Fixtures.makeSeries(name: "y", labels: ["service": "beta"], agg: "p99", samples: [(60, 4)]),
            ]
        )

        let outcome = ScatterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricPair(x: xResult, y: yResult)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded scatter model, got \(outcome)")
            return
        }
        #expect(model.chartModel.totalMatchedPairCount == 4)
        #expect(model.chartModel.cappedPairCount == 2)
        #expect(model.chartModel.points.map(\.groupLabel) == ["service=alpha", "service=beta"])
        #expect(model.chartModel.droppedPairsNotice?.contains("2 capped") == true)
    }
}
