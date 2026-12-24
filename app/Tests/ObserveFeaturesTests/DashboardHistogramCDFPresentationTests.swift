// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Histogram Widgets — CDF Presentation & Fail-Closed Validation")
struct DashboardHistogramCDFPresentationTests {
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("CDF mode computes exact 20/50/100 cumulative counts and percentages preserving tail buckets verbatim")
    func cdfModeComputesExactCumulativeSharesIncludingTailBuckets() {
        let result = MetricDistributionResult(
            name: "http.request.duration_ms",
            from: Self.baseNow.addingTimeInterval(-300),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    count: 10,
                    min: 0.0,
                    max: 500.0,
                    relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0.0, upper: 10.0, count: 2),
                        MetricDistributionBucket(lower: 10.0, upper: 25.0, count: 3),
                        MetricDistributionBucket(lower: 495.0, upper: 500.0, count: 5),
                    ]
                )
            ]
        )
        let widget = makeHistogramWidget(metric: "http.request.duration_ms", histogramMode: .cdf, unit: "ms")
        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: makeBoard(widget: widget),
            data: .metricDistribution(result),
            locale: Self.posix
        )

        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded CDF presentation, got \(outcome)")
            return
        }

        #expect(model.chartModel.displayMode == .cdf)
        #expect(model.subtitle == "cumulative distribution")
        #expect(model.accessibilitySummary.contains("cumulative distribution"))
        #expect(model.chartModel.series.count == 1)

        let bins = model.chartModel.series[0].bins
        #expect(bins.count == 3)
        #expect(bins.map(\.count) == [2, 3, 5])
        #expect(bins.map(\.cumulativeCount) == [2, 5, 10])
        #expect(bins.map(\.cumulativePercent) == [20.0, 50.0, 100.0])
        #expect(bins.map(\.formattedCumulativePercent) == ["20%", "50%", "100%"])
        #expect(bins[2].lower == 495.0 && bins[2].upper == 500.0)
    }

    @Test("CDF mode computes independent 0%–100% curves per group without stacking")
    func cdfModeComputesIndependentMultiGroupCurves() {
        let grouped = makeGroupedDistributionResult()
        let widget = makeHistogramWidget(
            metric: "http.request.duration_ms",
            groupBy: ["service"],
            histogramMode: .cdf,
            unit: "ms"
        )
        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: makeBoard(widget: widget),
            data: .metricDistribution(grouped),
            locale: Self.posix
        )

        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded grouped CDF presentation, got \(outcome)")
            return
        }

        #expect(model.subtitle == "cumulative distribution · by service")
        #expect(model.chartModel.series.count == 2)
        #expect(model.chartModel.series[0].name == "api")
        #expect(model.chartModel.series[0].bins.map(\.cumulativePercent) == [20.0, 50.0, 100.0])
        #expect(model.chartModel.series[1].name == "worker")
        #expect(model.chartModel.series[1].bins.map(\.cumulativePercent) == [75.0, 100.0])
    }

    @Test("Empty distribution returns .empty while malformed distributions fail closed with .dataError")
    func emptyAndMalformedDistributionsFailClosed() {
        let cdfWidget = makeHistogramWidget(metric: "http.latency_ms", histogramMode: .cdf, unit: "ms")
        let barsWidget = makeHistogramWidget(metric: "http.latency_ms", histogramMode: .bars, unit: "ms")

        let emptyResult = MetricDistributionResult(
            name: "http.latency_ms",
            from: Self.baseNow.addingTimeInterval(-60),
            to: Self.baseNow,
            series: []
        )
        let emptyOutcome = HistogramWidgetPresentationBuilder.build(
            widget: cdfWidget,
            document: makeBoard(widget: cdfWidget),
            data: .metricDistribution(emptyResult),
            locale: Self.posix
        )
        if case .empty(let title, _) = emptyOutcome {
            #expect(title == "No distribution data")
        } else {
            Issue.record("Expected .empty for empty series list, got \(emptyOutcome)")
        }

        for (label, badSeries) in makeInvalidSeriesCases() {
            let result = MetricDistributionResult(
                name: "http.latency_ms",
                from: Self.baseNow.addingTimeInterval(-60),
                to: Self.baseNow,
                series: [badSeries]
            )
            for widget in [cdfWidget, barsWidget] {
                let outcome = HistogramWidgetPresentationBuilder.build(
                    widget: widget,
                    document: makeBoard(widget: widget),
                    data: .metricDistribution(result),
                    locale: Self.posix
                )
                if case .dataError(let title, _) = outcome {
                    #expect(title == "Invalid distribution data", "Failed for case '\(label)'")
                } else {
                    Issue.record("Expected .dataError for '\(label)' in mode \(widget.effectiveHistogramMode)")
                }
            }
        }
    }
}

extension DashboardHistogramCDFPresentationTests {
    private func makeGroupedDistributionResult() -> MetricDistributionResult {
        MetricDistributionResult(
            name: "http.request.duration_ms",
            from: Self.baseNow.addingTimeInterval(-300),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "api"],
                    count: 10,
                    min: 0,
                    max: 30,
                    relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0, upper: 10, count: 2),
                        MetricDistributionBucket(lower: 10, upper: 20, count: 3),
                        MetricDistributionBucket(lower: 20, upper: 30, count: 5),
                    ]
                ),
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "worker"],
                    count: 4,
                    min: 0,
                    max: 30,
                    relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0, upper: 15, count: 3),
                        MetricDistributionBucket(lower: 15, upper: 30, count: 1),
                    ]
                ),
            ]
        )
    }

    private func makeInvalidSeriesCases() -> [(String, MetricDistributionSeries)] {
        makeInvalidCountSeriesCases() + makeInvalidBoundsSeriesCases()
    }

    private func makeInvalidCountSeriesCases() -> [(String, MetricDistributionSeries)] {
        [
            (
                "inconsistent total (sum != count)",
                MetricDistributionSeries(
                    type: .distribution, count: 10, min: 0, max: 20, relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0, upper: 10, count: 2),
                        MetricDistributionBucket(lower: 10, upper: 20, count: 3),
                    ]
                )
            ),
            (
                "zero-count bucket",
                MetricDistributionSeries(
                    type: .distribution, count: 5, min: 0, max: 20, relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0, upper: 10, count: 0),
                        MetricDistributionBucket(lower: 10, upper: 20, count: 5),
                    ]
                )
            ),
            (
                "empty buckets on series",
                MetricDistributionSeries(
                    type: .distribution, count: 5, min: 0, max: 20, relativeAccuracy: 0.01, buckets: []
                )
            ),
            (
                "zero series count",
                MetricDistributionSeries(
                    type: .distribution, count: 0, min: 0, max: 20, relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 0, upper: 20, count: 1)]
                )
            ),
            (
                "bucket count Int64 overflow",
                MetricDistributionSeries(
                    type: .distribution, count: Int64.max, min: 0, max: 20, relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 0, upper: 10, count: Int64.max),
                        MetricDistributionBucket(lower: 10, upper: 20, count: 1),
                    ]
                )
            ),
        ]
    }

    private func makeInvalidBoundsSeriesCases() -> [(String, MetricDistributionSeries)] {
        [
            (
                "out-of-range lower bound",
                MetricDistributionSeries(
                    type: .distribution, count: 5, min: 10, max: 20, relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 5, upper: 20, count: 5)]
                )
            ),
            (
                "out-of-range upper bound",
                MetricDistributionSeries(
                    type: .distribution, count: 5, min: 0, max: 20, relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 0, upper: 25, count: 5)]
                )
            ),
            (
                "unsorted / overlapping bucket ordering",
                MetricDistributionSeries(
                    type: .distribution, count: 10, min: 0, max: 30, relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 10, upper: 25, count: 5),
                        MetricDistributionBucket(lower: 20, upper: 30, count: 5),
                    ]
                )
            ),
        ]
    }

    private func makeHistogramWidget(
        metric: String,
        groupBy: [String] = [],
        histogramMode: DashboardHistogramMode? = nil,
        unit: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
            kind: .known(.histogram),
            title: "Latency",
            metric: metric,
            groupBy: groupBy,
            unit: unit,
            histogramMode: histogramMode
        )
    }

    private func makeBoard(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            dashboard: "hist-cdf",
            title: "Histogram CDF",
            range: "1h",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "S1",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }
}
