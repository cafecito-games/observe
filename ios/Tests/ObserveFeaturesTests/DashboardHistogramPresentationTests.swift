// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Histogram Widgets — Presentation & Rebinning")
struct DashboardHistogramPresentationTests {
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Presentation builder rebins dense DDSketch fixture while preserving exact count and accurate quantiles")
    func presentationBuilderHandlesPopulatedFixture() throws {
        let fixture = try ObserveContractFixtures.populatedMetricDistributionResult()
        let widget = makeHistogramWidget(title: "Tick duration", metric: "game.tick.duration_ms")
        let document = makeBoard(widget: widget)

        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricDistribution(fixture),
            locale: Self.posix
        )

        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded histogram presentation, got \(outcome)")
            return
        }

        #expect(model.unit == .milliseconds && model.totalSampleCount == 100)
        #expect(model.rawBucketCount == fixture.series[0].buckets.count)
        #expect(
            model.displayBinCount >= 1 && model.displayBinCount <= HistogramWidgetPresentationBuilder.maxDisplayBins)

        let displayedSum = model.chartModel.series.flatMap(\.bins).reduce(Int64(0)) { $0 + $1.count }
        #expect(displayedSum == 100)

        let summary = model.chartModel.summary
        #expect(summary.formattedTotalCount == "100" && summary.formattedMin == "0.5 ms")
        #expect(summary.formattedMax == "50 ms")
        if let p50 = summary.p50, let p90 = summary.p90, let p99 = summary.p99 {
            #expect(p50 >= 20 && p50 <= 30 && p90 >= 40 && p90 <= 48 && p99 >= 47 && p99 <= 50)
            #expect(summary.minValue <= p50 && p50 <= p90 && p90 <= p99 && p99 <= summary.maxValue)
        } else {
            Issue.record("Expected client-estimated p50/p90/p99 quantiles")
        }
        #expect(model.subtitle == "distribution" && model.accessibilitySummary.contains("100 samples"))
    }

    @Test("Presentation builder renders grouped distribution fixture with aligned bins")
    func presentationBuilderHandlesGroupedFixture() throws {
        let grouped = try ObserveContractFixtures.populatedGroupedMetricDistributionResult()
        let widget = makeHistogramWidget(
            title: "System tick",
            metric: "game.tick.system_ms",
            groupBy: ["system"],
            unit: "ms"
        )
        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: makeBoard(widget: widget),
            data: .metricDistribution(grouped),
            locale: Self.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded grouped histogram, got \(outcome)")
            return
        }
        #expect(model.chartModel.series.count == 2 && model.totalSampleCount == 2)
        #expect(model.subtitle == "distribution · by system")
        #expect(model.chartModel.series.map(\.totalCount) == [1, 1])
    }

    @Test("Presentation builder preserves small adaptive server buckets verbatim")
    func presentationBuilderPreservesSmallAdaptiveBuckets() {
        let smallResult = MetricDistributionResult(
            name: "api.latency",
            from: Self.baseNow.addingTimeInterval(-60),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    count: 15,
                    min: 10,
                    max: 40,
                    relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 10, upper: 20, count: 5),
                        MetricDistributionBucket(lower: 20, upper: 40, count: 10),
                    ]
                )
            ]
        )
        let widget = makeHistogramWidget(title: "Small", metric: "api.latency")
        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: makeBoard(widget: widget),
            data: .metricDistribution(smallResult),
            locale: Self.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded small adaptive histogram")
            return
        }
        #expect(model.displayBinCount == 2 && model.chartModel.series[0].bins[0].lower == 10)
        #expect(model.chartModel.series[0].bins[1].upper == 40)
    }

    @Test("Presentation builder handles empty fixture and degenerate single-value distributions")
    func presentationBuilderHandlesEmptyAndDegenerate() throws {
        let empty = try ObserveContractFixtures.emptyMetricDistributionResult()
        let widget = makeHistogramWidget(title: "Latency", metric: "api.latency", unit: "ms")
        let document = makeBoard(widget: widget)

        let emptyOutcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricDistribution(empty),
            locale: Self.posix
        )
        if case .empty(let title, _) = emptyOutcome {
            #expect(title == "No distribution data")
        } else {
            Issue.record("Expected empty outcome for empty fixture")
        }

        let degenerate = MetricDistributionResult(
            name: "api.latency",
            from: Self.baseNow.addingTimeInterval(-60),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    count: 4,
                    min: 12,
                    max: 12,
                    relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 12, upper: 12, count: 4)]
                )
            ]
        )
        let degenerateOutcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricDistribution(degenerate),
            locale: Self.posix
        )
        guard case .loaded(let model) = degenerateOutcome else {
            Issue.record("Expected loaded degenerate histogram")
            return
        }
        #expect(model.displayBinCount == 1 && model.chartModel.summary.p50 == nil)
        #expect(model.chartModel.series[0].bins[0].formattedRange == "12 ms")
    }

    @Test("Presentation builder rejects incompatible payloads and non-finite bounds")
    func presentationBuilderHandlesDataErrors() {
        let widget = makeHistogramWidget(title: "Latency", metric: "api.latency", unit: "ms")
        let document = makeBoard(widget: widget)

        let incompatibleOutcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .sessions([]),
            locale: Self.posix
        )
        if case .dataError(let title, _) = incompatibleOutcome {
            #expect(title == "Incompatible widget data")
        } else {
            Issue.record("Expected incompatible widget data error")
        }

        let invalidResult = MetricDistributionResult(
            name: "bad",
            from: Self.baseNow.addingTimeInterval(-60),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    count: 1,
                    min: .nan,
                    max: 10,
                    relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 0, upper: 10, count: 1)]
                )
            ]
        )
        let invalidOutcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metricDistribution(invalidResult),
            locale: Self.posix
        )
        if case .dataError(let title, _) = invalidOutcome {
            #expect(title == "Invalid distribution data")
        } else {
            Issue.record("Expected invalid distribution data error")
        }
    }
}

extension DashboardHistogramPresentationTests {
    @Test("Aggregate quantile estimation handles coincident and overlapping non-aligned multi-series buckets")
    func aggregateQuantileEstimationAcrossGroupedSeries() {
        let coincident = [
            MetricDistributionBucket(lower: 0, upper: 10, count: 50),
            MetricDistributionBucket(lower: 0, upper: 10, count: 50),
        ]
        let coincidentP50 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.50, from: coincident, totalCount: 100, minValue: 0, maxValue: 10
        )
        let coincidentP90 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.90, from: coincident, totalCount: 100, minValue: 0, maxValue: 10
        )
        #expect(abs((coincidentP50 ?? -1) - 5.0) < 1e-9)
        #expect(abs((coincidentP90 ?? -1) - 9.0) < 1e-9)

        let overlapping = [
            MetricDistributionBucket(lower: 0, upper: 10, count: 50),
            MetricDistributionBucket(lower: 5, upper: 15, count: 50),
        ]
        let overlapP50 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.50, from: overlapping, totalCount: 100, minValue: 0, maxValue: 15
        )
        let overlapP90 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.90, from: overlapping, totalCount: 100, minValue: 0, maxValue: 15
        )
        #expect(abs((overlapP50 ?? -1) - 7.5) < 1e-9)
        #expect(abs((overlapP90 ?? -1) - 13.0) < 1e-9)

        let mixedPointAndInterval = [
            MetricDistributionBucket(lower: 5, upper: 5, count: 50),
            MetricDistributionBucket(lower: 0, upper: 10, count: 50),
        ]
        let mixedP50 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.50, from: mixedPointAndInterval, totalCount: 100, minValue: 0, maxValue: 10
        )
        let mixedP90 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.90, from: mixedPointAndInterval, totalCount: 100, minValue: 0, maxValue: 10
        )
        #expect(abs((mixedP50 ?? -1) - 5.0) < 1e-9)
        #expect(abs((mixedP90 ?? -1) - 8.0) < 1e-9)
    }

    @Test("Presentation builder computes accurate summary quantiles for grouped coincident series")
    func presentationBuilderAggregatesGroupedCoincidentSeriesQuantiles() {
        let groupedResult = MetricDistributionResult(
            name: "api.latency",
            from: Self.baseNow.addingTimeInterval(-60),
            to: Self.baseNow,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "api"],
                    count: 50,
                    min: 0,
                    max: 10,
                    relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 0, upper: 10, count: 50)]
                ),
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "worker"],
                    count: 50,
                    min: 0,
                    max: 10,
                    relativeAccuracy: 0.01,
                    buckets: [MetricDistributionBucket(lower: 0, upper: 10, count: 50)]
                ),
            ]
        )
        let widget = makeHistogramWidget(title: "Latency", metric: "api.latency", groupBy: ["service"])
        let outcome = HistogramWidgetPresentationBuilder.build(
            widget: widget,
            document: makeBoard(widget: widget),
            data: .metricDistribution(groupedResult),
            locale: Self.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded grouped histogram")
            return
        }
        #expect(model.chartModel.summary.formattedP50 == "5 ms")
        #expect(model.chartModel.summary.formattedP90 == "9 ms")
        #expect(model.chartModel.summary.formattedP99 == "9.9 ms")
        #expect(model.accessibilitySummary.contains("estimated p50 5 ms"))
    }

    @Test("Quantile boundary before empty gap and later point mass avoids floating-point drift")
    func quantileBoundaryBeforeEmptyGapAndPointMassIsExact() {
        let buckets = [
            MetricDistributionBucket(lower: 0, upper: 0.1, count: 1),
            MetricDistributionBucket(lower: 0, upper: 1.3, count: 3),
            MetricDistributionBucket(lower: 2.3, upper: 2.3, count: 4),
        ]
        let p50 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.50, from: buckets, totalCount: 8, minValue: 0, maxValue: 2.3
        )
        #expect(abs((p50 ?? -1) - 1.3) < 1e-9)

        let ulpBoundaryBuckets = [
            MetricDistributionBucket(lower: 0, upper: 10, count: 14),
            MetricDistributionBucket(lower: 20, upper: 20, count: 86),
        ]
        let p14 = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.14, from: ulpBoundaryBuckets, totalCount: 100, minValue: 0, maxValue: 20
        )
        #expect(abs((p14 ?? -1) - 10.0) < 1e-9)

        let wideFollowingInterval = [
            MetricDistributionBucket(lower: 0, upper: 0, count: 1),
            MetricDistributionBucket(lower: 0, upper: 1e15, count: 1),
        ]
        let slightlyAbovePoint = HistogramWidgetPresentationBuilder.estimateQuantile(
            0.50000000000025, from: wideFollowingInterval, totalCount: 2, minValue: 0, maxValue: 1e15
        )
        #expect(abs((slightlyAbovePoint ?? -1) - 500.0) < 1.0)
    }

    private func makeHistogramWidget(
        title: String,
        metric: String,
        groupBy: [String] = [],
        unit: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
            kind: .known(.histogram),
            title: title,
            metric: metric,
            groupBy: groupBy,
            unit: unit
        )
    }

    private func makeBoard(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            dashboard: "hist-pres",
            title: "Histogram Presentation",
            range: "1h",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Latency",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }
}
