// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Distributions & Correlation gallery sheet (`gallery-distributions-{dark,light}.png`).
internal enum ShowcaseDistributionsGalleryBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-distributions"
        let histogram = makeLatencyHistogram(sectionID: slug, row: 0, widgetIndex: 0, span: 6)
        let cdf = makeLatencyCDF(sectionID: slug, row: 0, widgetIndex: 1, span: 6)
        let boxPlot = makeEndpointBoxPlot(sectionID: slug, row: 1, widgetIndex: 0, span: 6)
        let heatmap = makeDistributionHeatmap(sectionID: slug, row: 1, widgetIndex: 1, span: 6)
        let scatter = makeThroughputScatter(sectionID: slug, row: 2, widgetIndex: 0, span: 6)
        let calendar = makeDeployCalendar(sectionID: slug, row: 2, widgetIndex: 1, span: 6)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 03",
            title: "Distributions & Correlation",
            subtitle: "histogram (bars & CDF) · box_plot · heatmap (distribution) · scatter · calendar_heatmap",
            badgeText: "Last 1h · 90d calendar",
            queries: [
                "throughput_rps": DashboardNamedQuery(
                    metric: "http.server.rps", groupBy: ["service"], aggregation: .rate),
                "latency_p99": DashboardNamedQuery(
                    metric: "http.server.duration", groupBy: ["service"], aggregation: .p99),
            ],
            rows: [
                ShowcaseRow(height: .medium, minimumHeightOverride: 268, entries: [histogram, cdf]),
                ShowcaseRow(height: .medium, minimumHeightOverride: 280, entries: [boxPlot, heatmap]),
                ShowcaseRow(height: .tall, minimumHeightOverride: 292, entries: [scatter, calendar]),
            ]
        )
    }

    private static func makeLatencyHistogram(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.histogram),
            title: "Checkout Latency Histogram",
            span: span,
            metric: "http.server.duration",
            unit: "ms",
            histogramMode: .bars
        )
        let distribution = MetricDistributionResult(
            name: "http.server.duration",
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            series: [Factory.makeCheckoutLatencyDistributionSeries()]
        )
        return ShowcaseWidgetEntry(widget: widget, data: .metricDistribution(distribution))
    }

    private static func makeLatencyCDF(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.histogram),
            title: "Cumulative Latency (CDF)",
            span: span,
            metric: "http.server.duration",
            unit: "ms",
            histogramMode: .cdf
        )
        let distribution = MetricDistributionResult(
            name: "http.server.duration",
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            series: [
                Factory.makeCheckoutLatencyDistributionSeries(
                    labels: ["region": "us-east"], scaleFactor: 1.0, offsetMilliseconds: 0
                ),
                Factory.makeCheckoutLatencyDistributionSeries(
                    labels: ["region": "eu-west"], scaleFactor: 0.78, offsetMilliseconds: 4
                ),
            ]
        )
        return ShowcaseWidgetEntry(widget: widget, data: .metricDistribution(distribution))
    }

    private static func makeEndpointBoxPlot(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.boxPlot),
            title: "Endpoint Latency Quartiles",
            span: span,
            metric: "http.server.duration",
            groupBy: ["route"],
            unit: "ms"
        )
        let specs = [
            ShowcaseBoxPlotSpec(
                route: "POST /checkout", minimum: 98, p25: 138, p50: 168, p75: 204, maximum: 268, count: 1_840),
            ShowcaseBoxPlotSpec(
                route: "POST /capture", minimum: 142, p25: 186, p50: 218, p75: 256, maximum: 312, count: 1_220),
            ShowcaseBoxPlotSpec(
                route: "GET /cart", minimum: 36, p25: 62, p50: 84, p75: 112, maximum: 158, count: 3_410),
            ShowcaseBoxPlotSpec(
                route: "POST /auth", minimum: 18, p25: 34, p50: 48, p75: 66, maximum: 98, count: 2_690),
        ]
        let distribution = MetricDistributionResult(
            name: "http.server.duration",
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            series: specs.map(Factory.makeBoxPlotDistributionSeries)
        )
        return ShowcaseWidgetEntry(widget: widget, data: .metricDistribution(distribution))
    }

    private static func makeDistributionHeatmap(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.heatmap),
            title: "Latency Distribution Over Time",
            span: span,
            metric: "http.server.duration",
            heatmapMode: .distribution,
            step: "5m",
            unit: "ms"
        )
        let boundaries: [Double] = [10, 25, 45, 75, 120, 180, 260, 380, 520]
        let slices = makeDistributionSlices()
        let totalCount = slices.reduce(Int64(0)) { $0 + $1.count }
        let buckets = makeDistributionBuckets(boundaries: boundaries, slices: slices)
        let series = MetricDistributionSeries(
            type: .distribution,
            unit: "ms",
            count: totalCount,
            min: 10,
            max: 520,
            relativeAccuracy: 0.01,
            buckets: buckets,
            p25: 44,
            p50: 76,
            p75: 132,
            slices: slices
        )
        let distribution = MetricDistributionResult(
            name: "http.server.duration",
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            stepSeconds: 300,
            boundaries: boundaries,
            series: [series]
        )
        return ShowcaseWidgetEntry(widget: widget, data: .metricDistribution(distribution))
    }

    private static func makeDistributionSlices() -> [MetricDistributionSlice] {
        let profiles: [[Int64]] = [
            [18, 42, 64, 34, 14, 4, 1, 0],
            [16, 46, 68, 36, 12, 3, 1, 0],
            [14, 44, 62, 38, 16, 6, 2, 0],
            [12, 36, 54, 42, 24, 12, 4, 1],
            [10, 28, 46, 48, 32, 18, 8, 3],
            [8, 20, 38, 44, 38, 28, 16, 7],
            [6, 16, 32, 38, 42, 36, 22, 11],
            [9, 24, 44, 46, 30, 20, 10, 4],
            [14, 38, 58, 38, 18, 8, 3, 1],
            [18, 44, 66, 34, 14, 5, 2, 0],
            [20, 48, 64, 32, 12, 4, 1, 0],
            [19, 46, 62, 30, 10, 3, 1, 0],
        ]
        return profiles.enumerated().map { index, counts in
            MetricDistributionSlice(
                start: Factory.oneHourStart.addingTimeInterval(Double(index) * 300),
                count: counts.reduce(0, +),
                counts: counts
            )
        }
    }

    private static func makeDistributionBuckets(
        boundaries: [Double],
        slices: [MetricDistributionSlice]
    ) -> [MetricDistributionBucket] {
        (0..<(boundaries.count - 1)).map { binIndex in
            let binTotal = slices.reduce(Int64(0)) { partial, slice in
                partial + (slice.counts?[binIndex] ?? 0)
            }
            return MetricDistributionBucket(
                lower: boundaries[binIndex],
                upper: boundaries[binIndex + 1],
                count: binTotal
            )
        }
    }
}

extension ShowcaseDistributionsGalleryBoard {
    private static func makeThroughputScatter(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.scatter),
            title: "Throughput vs p99 Latency",
            span: span,
            step: "5m",
            xQuery: "throughput_rps",
            yQuery: "latency_p99",
            xLabel: "Throughput",
            yLabel: "p99 Latency",
            xUnit: "req/s",
            yUnit: "ms"
        )
        let checkoutPairs: [(Double, Double)] = [
            (840, 102), (910, 112), (980, 118), (1_040, 126), (1_120, 136), (1_190, 144),
            (1_260, 156), (1_340, 168), (1_420, 184), (1_490, 212), (1_560, 248), (1_380, 174),
        ]
        let paymentsPairs: [(Double, Double)] = [
            (320, 148), (360, 158), (410, 170), (450, 182), (490, 198), (520, 214),
            (560, 232), (610, 264), (640, 294), (580, 242), (470, 190), (430, 176),
        ]
        let catalogPairs: [(Double, Double)] = [
            (620, 38), (690, 42), (740, 45), (810, 48), (870, 52), (920, 56),
            (980, 60), (1_040, 64), (1_100, 69), (960, 58), (840, 50), (770, 46),
        ]
        let groups: [(String, [(Double, Double)])] = [
            ("checkout", checkoutPairs),
            ("payments", paymentsPairs),
            ("catalog", catalogPairs),
        ]
        let xResult = Factory.makeMetricResult(
            name: "http.server.rps",
            series: groups.map { service, pairs in
                Factory.makeSeries(
                    name: "http.server.rps", type: .distribution, unit: "req/s",
                    labels: ["service": service], aggregation: .rate, values: pairs.map(\.0), stepSeconds: 300
                )
            }
        )
        let yResult = Factory.makeMetricResult(
            name: "http.server.duration",
            series: groups.map { service, pairs in
                Factory.makeSeries(
                    name: "http.server.duration", type: .distribution, unit: "ms",
                    labels: ["service": service], aggregation: .p99, values: pairs.map(\.1), stepSeconds: 300
                )
            }
        )
        return ShowcaseWidgetEntry(widget: widget, data: .metricPair(x: xResult, y: yResult))
    }

    private static func makeDeployCalendar(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let dayCount = 90
        let calendarEnd = Factory.referenceNow
        let calendarStart = calendarEnd.addingTimeInterval(Double(-(dayCount - 1)) * 86_400)
        let window = DashboardAbsoluteWindow(from: calendarStart, to: calendarEnd)

        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.calendarHeatmap),
            title: "90-Day Deploy & Incident Activity",
            span: span,
            range: "2160h",
            metric: "deployments.daily.count",
            aggregation: .sum,
            unit: "deploys",
            timeZone: "UTC",
            weekStart: .monday
        )
        let points = (0..<dayCount).map { dayOffset -> MetricPoint in
            let timestamp = calendarStart.addingTimeInterval(Double(dayOffset) * 86_400)
            let weekday = (dayOffset + 1) % 7
            let isWeekend = weekday == 5 || weekday == 6
            let base = isWeekend ? (dayOffset % 5 == 0 ? 1.0 : 0.0) : Double(((dayOffset * 7 + 3) % 6) + 1)
            let spike = (dayOffset == 24 || dayOffset == 53 || dayOffset == 78) ? 5.0 : 0.0
            return MetricPoint(timestamp: timestamp, values: ["sum": base + spike], count: 1)
        }
        let series = MetricSeries(
            name: "deployments.daily.count",
            type: .counter,
            unit: "deploys",
            points: points,
            summary: ["sum": points.reduce(0) { $0 + ($1.values["sum"] ?? 0) }]
        )
        let result = Factory.makeMetricResult(
            name: "deployments.daily.count",
            from: calendarStart,
            to: calendarEnd,
            step: 86_400,
            series: [series]
        )
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindowOverride: window,
            effectiveTimeRangeOverride: .absolute(from: calendarStart, to: calendarEnd)
        )
    }
}
