// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard 100% Normalized Stacked Area Presentations")
struct DashboardStackedAreaPercentTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let t0 = Fixtures.baseNow.addingTimeInterval(-180)
    private static let t1 = Fixtures.baseNow.addingTimeInterval(-120)
    private static let t2 = Fixtures.baseNow.addingTimeInterval(-60)

    @Test(
        "Metric stacked_area in percent mode is order-deterministic, preserves raw summaries, and propagates coverage")
    func metricStackedAreaPercentModeDeterminismAndCoverage() {
        let series2xx = Self.makeMetricSeries("2xx", points: [(Self.t0, 3), (Self.t1, 0), (Self.t2, 30)], summary: 33)
        let series5xx = Self.makeMetricSeries("5xx", points: [(Self.t0, 1), (Self.t1, 0), (Self.t2, 10)], summary: 11)
        let widget = Self.makePercentMetricWidget()
        let doc = Fixtures.makeDocument(widgets: [widget])

        let outA = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .metric(primary: Self.makeQueryResult([series5xx, series2xx]), previousWindow: nil),
            locale: Fixtures.posix
        )
        let outB = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .metric(primary: Self.makeQueryResult([series2xx, series5xx]), previousWindow: nil),
            locale: Fixtures.posix
        )
        #expect(outA == outB)
        guard case .loaded(let model) = outA else {
            Issue.record("Expected loaded percent stacked_area, got \(outA)")
            return
        }
        #expect(model.stackMode == .percent && model.subtitle.contains("100%"))
        #expect(model.series.map(\.name) == ["2xx", "5xx"])
        #expect(model.series[0].allPoints.map(\.sharePercent) == [75, 75])
        #expect(model.series[1].allPoints.map(\.sharePercent) == [25, 25])
        #expect(model.series[0].allPoints.map(\.rawValue) == [3, 30])
        #expect(model.series[1].allPoints.map(\.rawValue) == [1, 10])
        #expect(model.series[0].formattedSummaryShare == "75%" && model.series[0].formattedSummaryValue == "33/s")
        #expect(model.series[1].formattedSummaryShare == "25%" && model.series[1].formattedSummaryValue == "11/s")
        #expect(model.coverage.zeroTotalBucketCount == 1 && model.coverage.topSeriesLimit == 5)
        #expect(model.zeroTotalTimestamps == [Self.t1] && model.accessibilitySummary.contains("Incomplete coverage:"))
    }

    @Test("Metric stacked_area fails closed on negative values, all-zero windows, and out-of-range thresholds")
    func negativeAllZeroAndThresholdFailures() {
        let widget = Fixtures.makeWidget(
            type: .stackedArea, metric: "queue.delta", groupBy: ["worker"], aggregation: .sum, stackMode: .percent
        )
        let negSeries = Self.makeMetricSeries(
            "a", metric: "queue.delta", agg: "sum", points: [(Self.t0, 10), (Self.t1, -4)], summary: 6)
        let negOut = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: Self.makeQueryResult([negSeries], name: "queue.delta", to: Self.t1), previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .dataError(let negTitle, _) = negOut else {
            Issue.record("Expected dataError for negative value, got \(negOut)")
            return
        }
        #expect(negTitle == "Negative values in 100% stacked area")

        let zeroSeries = Self.makeMetricSeries("2xx", agg: "sum", points: [(Self.t0, 0), (Self.t1, 0)], summary: 0)
        let zeroOut = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: Self.makeQueryResult([zeroSeries], to: Self.t1), previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .empty(let zeroTitle, let zeroSub) = zeroOut else {
            Issue.record("Expected empty all-zero state, got \(zeroOut)")
            return
        }
        #expect(zeroTitle == "No percentage shares" && zeroSub.contains("summed to zero"))

        let badThresholdWidget = Fixtures.makeWidget(
            type: .stackedArea, metric: "http.requests", aggregation: .sum, stackMode: .percent,
            threshold: DashboardThresholdRule(op: .greaterThan, value: 120)
        )
        let thresholdOut = StackedAreaWidgetPresentationBuilder.build(
            widget: badThresholdWidget, document: Fixtures.makeDocument(widgets: [badThresholdWidget]),
            data: .metric(primary: Self.makeQueryResult([zeroSeries], to: Self.t1), previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .dataError(let thresholdTitle, _) = thresholdOut else {
            Issue.record("Expected dataError for threshold, got \(thresholdOut)")
            return
        }
        #expect(thresholdTitle == "Invalid threshold")
    }

    @Test("Formula stacked_area supports percent normalization and fails closed on negative output")
    func formulaStackedAreaPercentAndNegativeRejection() {
        let seriesA = BatchMetricSeries(
            labels: ["class": "2xx"],
            points: [BatchMetricPoint(timestamp: Self.t0, value: 9), BatchMetricPoint(timestamp: Self.t1, value: 18)]
        )
        let seriesB = BatchMetricSeries(
            labels: ["class": "5xx"],
            points: [BatchMetricPoint(timestamp: Self.t0, value: 3), BatchMetricPoint(timestamp: Self.t1, value: 6)]
        )
        let widget = Fixtures.makeWidget(
            type: .stackedArea, title: "Formula status mix", formula: "a + b",
            groupBy: ["class"], aggregation: .sum, stackMode: .percent
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let loaded = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .formula(
                DashboardFormulaWidgetData(
                    from: Self.t0, to: Self.t1, step: 60,
                    primary: BatchFormulaResult(name: "mix", output: .series, series: [seriesB, seriesA])
                )
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = loaded else {
            Issue.record("Expected loaded formula percent stacked_area, got \(loaded)")
            return
        }
        #expect(model.stackMode == .percent && model.series.map(\.name) == ["2xx", "5xx"])
        #expect(model.series[0].allPoints.map(\.sharePercent) == [75, 75] && model.subtitle.contains("100%"))

        let negSeries = BatchMetricSeries(
            labels: ["class": "net"], points: [BatchMetricPoint(timestamp: Self.t0, value: -1)]
        )
        let negOut = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .formula(
                DashboardFormulaWidgetData(
                    from: Self.t0, to: Self.t1, step: 60,
                    primary: BatchFormulaResult(name: "diff", output: .series, series: [negSeries])
                )
            ),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = negOut {
            #expect(title == "Negative values in 100% stacked area")
        } else {
            Issue.record("Expected negative dataError for formula stacked_area, got \(negOut)")
        }
    }

    @Test("Log-backed stacked_area normalizes level shares and rejects truncated log pages")
    func logBackedStackedAreaPercentAndTruncation() {
        let logs: [LogRecord] = [
            LogRecord(timestamp: Self.t0, projectID: "api", level: .info, body: "ok"),
            LogRecord(timestamp: Self.t0.addingTimeInterval(5), projectID: "api", level: .info, body: "ok"),
            LogRecord(timestamp: Self.t0.addingTimeInterval(10), projectID: "api", level: .info, body: "ok"),
            LogRecord(timestamp: Self.t0.addingTimeInterval(15), projectID: "api", level: .error, body: "err"),
        ]
        let widget = Fixtures.makeWidget(type: .stackedArea, title: "Log level mix", stackMode: .percent)
        let doc = Fixtures.makeDocument(widgets: [widget])
        let loaded = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .log(
                primary: LogPage(logs: logs, nextCursor: nil, hasMore: false), previousWindow: nil, bucketStep: 60),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = loaded else {
            Issue.record("Expected loaded log stacked_area, got \(loaded)")
            return
        }
        #expect(model.stackMode == .percent && model.subtitle == "logs · 100%")
        #expect(model.series.map(\.name) == ["error", "info"])
        #expect(
            model.series[0].allPoints.map(\.sharePercent) == [25]
                && model.series[1].allPoints.map(\.sharePercent) == [75])

        let truncated = StackedAreaWidgetPresentationBuilder.build(
            widget: widget, document: doc,
            data: .log(
                primary: LogPage(logs: logs, nextCursor: "next", hasMore: true), previousWindow: nil, bucketStep: 60),
            locale: Fixtures.posix
        )
        if case .dataError(let title, _) = truncated {
            #expect(title == "Incomplete log window")
        } else {
            Issue.record("Expected truncated log dataError, got \(truncated)")
        }
    }

    @Test("StackedAreaWidgetView renders cleanly across compact, medium, tall, and glance layouts")
    @MainActor
    func stackedAreaWidgetViewResponsiveAndGlanceLayouts() {
        let presentation = Self.makeHostedPresentation()
        for height in [DashboardRowHeight.compact, .medium, .tall] {
            for mode in [DashboardPresentationMode.viewer, .glance] {
                let view = StackedAreaWidgetView(
                    title: "HTTP status mix", rowHeight: height, outcome: .loaded(presentation)
                )
                .environment(\.dashboardPresentationMode, mode)
                let controller = UIHostingController(rootView: view)
                controller.view.frame = CGRect(x: 0, y: 0, width: 340, height: 320)
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                #expect(controller.sizeThatFits(in: CGSize(width: 340, height: 600)).height > 0)
            }
        }
    }

    @Test("Formula stacked_area discloses incomplete coverage when a sibling series is all-gap")
    func formulaAllGapSiblingDisclosesIncompleteCoverage() {
        let formulaA = BatchMetricSeries(
            labels: ["class": "A"],
            points: [BatchMetricPoint(timestamp: Self.t0, value: 3), BatchMetricPoint(timestamp: Self.t1, value: 30)]
        )
        let formulaB = BatchMetricSeries(
            labels: ["class": "B"],
            points: [
                BatchMetricPoint(timestamp: Self.t0, value: nil), BatchMetricPoint(timestamp: Self.t1, value: nil),
            ]
        )
        let formulaWidget = Fixtures.makeWidget(
            type: .stackedArea, title: "Formula mix", formula: "a + b",
            groupBy: ["class"], aggregation: .sum, stackMode: .percent
        )
        let formulaOut = StackedAreaWidgetPresentationBuilder.build(
            widget: formulaWidget,
            document: Fixtures.makeDocument(widgets: [formulaWidget]),
            data: .formula(
                DashboardFormulaWidgetData(
                    from: Self.t0, to: Self.t1, step: 60,
                    primary: BatchFormulaResult(name: "mix", output: .series, series: [formulaA, formulaB])
                )
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = formulaOut else {
            Issue.record("Expected loaded formula stacked_area, got \(formulaOut)")
            return
        }
        #expect(model.expectedSeriesCount == 2 && model.coverage.partialSeriesBucketCount == 2)
        #expect(model.coverage.notice == "Incomplete coverage: 2 buckets missing series data")
        #expect(model.accessibilitySummary.contains("Incomplete coverage: 2 buckets missing series data"))
    }

    @Test("Metric stacked_area discloses incomplete coverage when a sibling series is all-gap")
    func metricAllGapSiblingDisclosesIncompleteCoverage() {
        let metricA = Self.makeMetricSeries("2xx", points: [(Self.t0, 3), (Self.t1, 30)], summary: 33)
        let metricB = MetricSeries(
            name: "http.requests", type: .counter, labels: ["status_class": "5xx"],
            points: [MetricPoint(timestamp: Self.t0, values: [:], count: 0)], summary: [:]
        )
        let metricWidget = Fixtures.makeWidget(
            type: .stackedArea, title: "HTTP mix", metric: "http.requests",
            groupBy: ["status_class"], aggregation: .rate, stackMode: .percent
        )
        let metricOut = StackedAreaWidgetPresentationBuilder.build(
            widget: metricWidget,
            document: Fixtures.makeDocument(widgets: [metricWidget]),
            data: .metric(primary: Self.makeQueryResult([metricA, metricB], to: Self.t1), previousWindow: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = metricOut else {
            Issue.record("Expected loaded metric stacked_area, got \(metricOut)")
            return
        }
        #expect(model.expectedSeriesCount == 2 && model.coverage.partialSeriesBucketCount == 2)
        #expect(model.coverage.notice == "Incomplete coverage: 2 buckets missing series data")
        #expect(model.accessibilitySummary.contains("Incomplete coverage: 2 buckets missing series data"))
    }
}

extension DashboardStackedAreaPercentTests {
    private static func makePercentMetricWidget() -> DashboardWidget {
        Fixtures.makeWidget(
            type: .stackedArea, title: "HTTP status mix", metric: "http.requests",
            groupBy: ["status_class"], top: 5, aggregation: .rate, unit: "req/s",
            stackMode: .percent,
            threshold: DashboardThresholdRule(op: .greaterThanOrEqual, value: 95, label: "95% SLO")
        )
    }

    private static func makeMetricSeries(
        _ value: String,
        metric: String = "http.requests",
        agg: String = "rate",
        points: [(Date, Double)],
        summary: Double
    ) -> MetricSeries {
        MetricSeries(
            name: metric, type: .counter, labels: ["status_class": value],
            points: points.map { MetricPoint(timestamp: $0.0, values: [agg: $0.1], count: 1) },
            summary: [agg: summary]
        )
    }

    private static func makeQueryResult(
        _ series: [MetricSeries],
        name: String = "http.requests",
        to endDate: Date = t2
    ) -> MetricQueryResult {
        MetricQueryResult(name: name, from: t0, to: endDate, step: 60, series: series)
    }

    private static func makeHostedPresentation() -> StackedAreaWidgetPresentation {
        StackedAreaWidgetPresentation(
            series: [
                ObserveStackedAreaSeries(
                    id: "2xx", name: "2xx",
                    segments: [
                        ObserveStackedAreaSegment(
                            id: "seg-0",
                            points: [
                                ObserveStackedAreaPoint(
                                    timestamp: t0, rawValue: 30, sharePercent: 75, bucketTotal: 40, yStart: 0, yEnd: 75
                                ),
                                ObserveStackedAreaPoint(
                                    timestamp: t1, rawValue: 30, sharePercent: 75, bucketTotal: 40, yStart: 0, yEnd: 75
                                ),
                            ]
                        )
                    ],
                    summaryValue: 60, formattedSummaryValue: "60 req/s",
                    summarySharePercent: 75, formattedSummaryShare: "75%"
                )
            ],
            unit: .custom("req/s"), stackMode: .percent,
            coverage: ObserveStackedAreaCoverage(zeroTotalBucketCount: 1, topSeriesLimit: 5),
            zeroTotalTimestamps: [t2], bucketStep: 60, timeDomain: t0...t2,
            threshold: ObserveChartThresholdRule(op: .greaterThanOrEqual, value: 95),
            aggregation: .rate, subtitle: "rate · 100%",
            accessibilitySummary: "HTTP status mix, 100% normalized"
        )
    }
}
