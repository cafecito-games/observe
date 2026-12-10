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
