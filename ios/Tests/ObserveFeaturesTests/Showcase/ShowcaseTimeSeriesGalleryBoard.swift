// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Time Series & Trends gallery sheet (`gallery-timeseries-{dark,light}.png`).
internal enum ShowcaseTimeSeriesGalleryBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-timeseries"
        let comparedEntry = ShowcaseHeroBoard.makeComparedLatencyEntry(
            sectionID: slug, row: 0, widgetIndex: 0, span: 6
        )
        let stackedAreaEntry = makeTrafficMixStackedArea(sectionID: slug, row: 0, widgetIndex: 1, span: 6)
        let quantileBandEntry = makeLatencyQuantileBand(sectionID: slug, row: 1, widgetIndex: 0, span: 6)
        let thresholdEntry = makeErrorBudgetThreshold(sectionID: slug, row: 1, widgetIndex: 1, span: 6)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 02",
            title: "Time Series & Trends",
            subtitle: "timeseries (compare & annotations) · stacked_area (100% percent) · quantile_band · threshold",
            badgeText: "Last 1h",
            queries: [
                "deploys": DashboardNamedQuery(source: .logs, search: "deploy"),
                "incidents": DashboardNamedQuery(source: .logs, search: "incident", levels: [.error]),
            ],
            rows: [
                ShowcaseRow(height: .tall, minimumHeightOverride: 296, entries: [comparedEntry, stackedAreaEntry]),
                ShowcaseRow(height: .medium, minimumHeightOverride: 268, entries: [quantileBandEntry, thresholdEntry]),
            ]
        )
    }

    private static func makeTrafficMixStackedArea(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.stackedArea),
            title: "Traffic Share by Service (100%)",
            span: span,
            metric: "http.requests.count",
            groupBy: ["service"],
            aggregation: .sum,
            step: "3m",
            unit: "req",
            stackMode: .percent
        )
        let buckets: [(String, [Double])] = [
            ("edge-gateway", [420, 435, 418, 442, 456, 430, 395, 380, 405, 425, 440, 448, 452, 438, 446, 455]),
            ("checkout-api", [280, 295, 310, 325, 340, 365, 390, 410, 375, 340, 320, 305, 295, 310, 300, 292]),
            ("catalog", [195, 190, 188, 192, 184, 178, 172, 168, 176, 185, 192, 198, 202, 196, 198, 204]),
            ("payments", [115, 118, 122, 128, 134, 148, 165, 178, 162, 142, 132, 124, 118, 122, 120, 116]),
        ]
        let series = buckets.map { service, values in
            Factory.makeSeries(
                name: "http.requests.count",
                type: .counter,
                unit: "req",
                labels: ["service": service],
                aggregation: .sum,
                values: values,
                stepSeconds: 240
            )
        }
        let result = Factory.makeMetricResult(name: "http.requests.count", step: 240, series: series)
        return ShowcaseWidgetEntry(widget: widget, data: .metric(primary: result, previousWindow: nil))
    }

    private static func makeLatencyQuantileBand(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.quantileBand),
            title: "API Latency Percentiles",
            span: span,
            metric: "http.server.duration",
            aggregations: [.p50, .p95, .p99],
            step: "3m",
            unit: "ms"
        )
        let p50Values = [34.0, 36, 35, 38, 41, 44, 42, 39, 37, 38, 40, 43, 48, 52, 49, 44, 40, 38, 36, 35]
        let p95Values = [78.0, 82, 84, 88, 96, 108, 102, 94, 88, 91, 95, 104, 122, 136, 128, 112, 98, 90, 85, 82]
        let p99Values = [
            124.0, 130, 134, 142, 158, 176, 166, 152, 140, 145,
            154, 168, 198, 224, 206, 178, 156, 142, 134, 128,
        ]
        let points = p50Values.indices.map { index in
            MetricPoint(
                timestamp: Factory.oneHourStart.addingTimeInterval(Double(index) * 180),
                values: ["p50": p50Values[index], "p95": p95Values[index], "p99": p99Values[index]],
                count: 120
            )
        }
        let series = MetricSeries(
            name: "http.server.duration",
            type: .distribution,
            unit: "ms",
            points: points,
            summary: ["p50": 40, "p95": 98, "p99": 158]
        )
        let result = Factory.makeMetricResult(name: "http.server.duration", series: [series])
        return ShowcaseWidgetEntry(widget: widget, data: .metric(primary: result, previousWindow: nil))
    }

    private static func makeErrorBudgetThreshold(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.timeseries),
            title: "Error Budget Burn Rate",
            span: span,
            metric: "slo.error_budget.burn_rate",
            aggregation: .avg,
            step: "3m",
            unit: "x",
            threshold: DashboardThresholdRule(op: .greaterThan, value: 2.0, label: "Page threshold (2x)")
        )
        let values = [
            0.42, 0.48, 0.51, 0.55, 0.64, 0.78, 0.96, 1.18, 1.44, 1.72,
            2.08, 2.34, 2.48, 2.26, 1.92, 1.54, 1.21, 0.94, 0.72, 0.58,
        ]
        let series = Factory.makeSeries(
            name: "slo.error_budget.burn_rate",
            unit: "x",
            labels: ["slo": "checkout-99.9"],
            aggregation: .avg,
            values: values
        )
        let result = Factory.makeMetricResult(name: "slo.error_budget.burn_rate", series: [series])
        return ShowcaseWidgetEntry(widget: widget, data: .metric(primary: result, previousWindow: nil))
    }
}
