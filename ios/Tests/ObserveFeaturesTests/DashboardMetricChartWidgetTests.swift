// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("Dashboard Metric Chart Widget Builders")
struct DashboardMetricChartWidgetTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    @Test("Time series keeps deterministic ordering, colors, and dash patterns when service series order changes")
    func timeSeriesDeterministicOrderAndThreshold() {
        let t0 = Fixtures.baseNow.addingTimeInterval(-180)
        let t1 = Fixtures.baseNow.addingTimeInterval(-120)
        let t2 = Fixtures.baseNow.addingTimeInterval(-60)
        let seriesA = makeSeries(
            name: "http.latency",
            label: ("service", "auth-api"),
            agg: "p95",
            points: [(t0, 110), (t1, 140), (t2, 130)],
            summary: ["p95": 140]
        )
        let seriesB = makeSeries(
            name: "http.latency",
            label: ("service", "checkout-api"),
            agg: "p95",
            points: [(t0, 220), (t2, 280)],
            summary: ["p95": 280]
        )
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            metric: "http.latency",
            groupBy: ["service"],
            top: 5,
            aggregation: .p95,
            threshold: DashboardThresholdRule(op: .greaterThanOrEqual, value: 250, label: "SLO")
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let fwd = MetricQueryResult(name: "http.latency", from: t0, to: t2, step: 60, series: [seriesA, seriesB])
        let rev = MetricQueryResult(name: "http.latency", from: t0, to: t2, step: 60, series: [seriesB, seriesA])
        let outFwd = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: fwd, previousWindow: nil),
            locale: Fixtures.posix
        )
        let outRev = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: rev, previousWindow: nil),
            locale: Fixtures.posix
        )
        #expect(outFwd == outRev)
        guard case .loaded(let model) = outFwd else {
            Issue.record("Expected loaded timeseries")
            return
        }
        #expect(model.series.map(\.name) == ["auth-api", "checkout-api"])
        #expect(model.series[0].strokePattern == .solid && model.series[1].strokePattern == .dashed)
        #expect(model.series[1].segments.count == 2 && model.subtitle == "p95 · by service · top 5")
    }

    @Test("Quantile band defaults to p50/p90/p99, chooses interior line, and turns missing quantiles into gaps")
    func quantileBandDefaultsAndMissingQuantileGaps() {
        let t0 = Fixtures.baseNow.addingTimeInterval(-180)
        let t1 = Fixtures.baseNow.addingTimeInterval(-120)
        let t2 = Fixtures.baseNow.addingTimeInterval(-60)
        let series = MetricSeries(
            name: "api.latency_ms",
            type: .distribution,
            unit: "ms",
            points: [
                MetricPoint(timestamp: t0, values: ["p50": 40, "p90": 90, "p99": 180], count: 20),
                MetricPoint(timestamp: t1, values: ["p50": 45, "p90": 95], count: 20),
                MetricPoint(timestamp: t2, values: ["p50": 50, "p90": 100, "p99": 210], count: 20),
            ]
        )
        let widget = Fixtures.makeWidget(type: .quantileBand, metric: "api.latency_ms")
        let outcome = QuantileBandWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: MetricQueryResult(name: "api.latency_ms", from: t0, to: t2, step: 60, series: [series]),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded quantile_band, got \(outcome)")
            return
        }
        #expect(model.requestedQuantiles == [.p50, .p90, .p99] && model.primaryLineQuantile == .p50)
        #expect(model.series[0].bandSegments.count == 2)
        #expect(model.series[0].bandSegments[0].samples.map(\.timestamp) == [t0])
        #expect(model.series[0].bandSegments[1].samples.map(\.timestamp) == [t2])
        #expect(
            QuantileBandWidgetPresentationBuilder.resolvePrimaryLineQuantile(quantiles: [.p90, .p95, .p99]) == .p95)
        #expect(QuantileBandWidgetPresentationBuilder.resolvePrimaryLineQuantile(quantiles: [.p90, .p99]) == .p90)
    }

    @Test("Stacked area enforces additive aggregations, deterministic stack order, and gap preservation")
    func stackedAreaAdditiveOrderAndGaps() {
        let t0 = Fixtures.baseNow.addingTimeInterval(-120)
        let t1 = Fixtures.baseNow.addingTimeInterval(-60)
        let t2 = Fixtures.baseNow
        let web = makeSeries(
            name: "http.requests",
            label: ("service", "web"),
            agg: "rate",
            points: [(t0, 30), (t1, 40), (t2, 50)]
        )
        let api = makeSeries(
            name: "http.requests",
            label: ("service", "api"),
            agg: "rate",
            points: [(t0, 10), (t2, 20)]
        )
        let widget = Fixtures.makeWidget(
            type: .stackedArea,
            metric: "http.requests",
            groupBy: ["service"],
            aggregation: .rate
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let outA = StackedAreaWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: MetricQueryResult(name: "http.requests", from: t0, to: t2, step: 60, series: [web, api]),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        let outB = StackedAreaWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: MetricQueryResult(name: "http.requests", from: t0, to: t2, step: 60, series: [api, web]),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        #expect(outA == outB)
        guard case .loaded(let model) = outA else {
            Issue.record("Expected loaded stacked_area, got \(outA)")
            return
        }
        #expect(model.series.map(\.name) == ["api", "web"] && model.series[0].segments.count == 2)
        #expect(model.series[1].allPoints.map(\.yStart) == [10, 0, 20])
        #expect(model.series[1].allPoints.map(\.yEnd) == [40, 40, 70])
    }

    @Test("Stacked area rejects non-additive aggregations with a widget data error")
    func stackedAreaRejectsNonAdditiveAggregation() {
        let widget = Fixtures.makeWidget(type: .stackedArea, metric: "http.requests", aggregation: .p99)
        let out = StackedAreaWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "http.requests", agg: .p99, value: 40),
                previousWindow: nil
            )
        )
        if case .dataError = out {
        } else {
            Issue.record("Expected dataError for non-additive stacked_area aggregation")
        }
    }

    @Test("Bar ranks descending with deterministic tie-breaking, long labels, and colour_by severity")
    func barRankingTieBreakingAndSeverity() {
        let longName = "payments-webhook-delivery-worker-eu-central-1-primary"
        let seriesList = [
            makeSummarySeries(name: "jobs.failed", worker: "zeta", sum: 50),
            makeSummarySeries(name: "jobs.failed", worker: "alpha", sum: 50),
            makeSummarySeries(name: "jobs.failed", worker: longName, sum: 250),
            makeSummarySeries(name: "jobs.failed", worker: "beta", sum: 10),
        ]
        let widget = Fixtures.makeWidget(
            type: .bar,
            metric: "jobs.failed",
            groupBy: ["worker"],
            top: 3,
            aggregation: .sum,
            colourBy: DashboardColourThresholds(warnAbove: 50, criticalAbove: 200)
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let from = Fixtures.baseNow.addingTimeInterval(-3_600)

        let outFwd = BarWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: MetricQueryResult(
                    name: "jobs.failed", from: from, to: Fixtures.baseNow, step: 60, series: seriesList),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        let outRev = BarWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(
                primary: MetricQueryResult(
                    name: "jobs.failed",
                    from: from,
                    to: Fixtures.baseNow,
                    step: 60,
                    series: seriesList.reversed()
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        #expect(outFwd == outRev)
        guard case .loaded(let model) = outFwd else {
            Issue.record("Expected loaded bar presentation")
            return
        }
        #expect(model.items.map(\.label) == [longName, "alpha", "zeta"])
        #expect(model.items.map(\.rank) == [1, 2, 3] && model.totalSeriesCount == 4)
        #expect(model.items.map(\.severity) == [.critical, .warning, .warning] && model.severity == .critical)
    }

    @Test("Heatmap enforces 5,000 cell cap with truncation notice and deterministic sorted rows")
    func heatmapTruncationAndDeterminism() {
        let timestamps = (0..<80).map { Fixtures.baseNow.addingTimeInterval(Double($0 - 80) * 60) }
        let series: [MetricSeries] = (0..<100).reversed().map { sIndex in
            let name = String(format: "svc-%03d", sIndex)
            let points = timestamps.enumerated().map { bIndex, ts in
                MetricPoint(timestamp: ts, values: ["p99": Double(sIndex * 10 + bIndex)], count: 1)
            }
            return MetricSeries(
                name: "rpc.latency",
                type: .distribution,
                unit: "ms",
                labels: ["service": name],
                points: points
            )
        }
        let result = MetricQueryResult(
            name: "rpc.latency",
            from: timestamps.first!,
            to: timestamps.last!,
            step: 60,
            series: series
        )
        let widget = Fixtures.makeWidget(type: .heatmap, metric: "rpc.latency", groupBy: ["service"], aggregation: .p99)
        let outcome = HeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: result, previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome, let groupHeatmap = model.groupHeatmap else {
            Issue.record("Expected loaded heatmap presentation")
            return
        }
        #expect(groupHeatmap.totalFiniteCellCount == 8_000 && groupHeatmap.renderedCellCount == 5_000)
        #expect(groupHeatmap.rows.first == "svc-000" && groupHeatmap.rows.last == "svc-099")
        #expect(groupHeatmap.columns.count == 50 && groupHeatmap.columns.last == timestamps.last)
        #expect(groupHeatmap.wasTruncated && groupHeatmap.truncationNotice?.contains("5000") == true)
    }
}

extension DashboardMetricChartWidgetTests {
    private func makeSeries(
        name: String,
        label: (String, String),
        agg: String,
        points: [(Date, Double)],
        summary: [String: Double] = [:]
    ) -> MetricSeries {
        MetricSeries(
            name: name,
            type: .distribution,
            unit: "ms",
            labels: [label.0: label.1],
            points: points.map { MetricPoint(timestamp: $0.0, values: [agg: $0.1], count: 5) },
            summary: summary
        )
    }

    private func makeSummarySeries(name: String, worker: String, sum: Double) -> MetricSeries {
        MetricSeries(
            name: name,
            type: .counter,
            labels: ["worker": worker],
            points: [],
            summary: ["sum": sum]
        )
    }
}
