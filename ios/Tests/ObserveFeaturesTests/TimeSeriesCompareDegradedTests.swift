// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Time Series Compare — Degraded Baselines & Row Heights")
struct TimeSeriesCompareDegradedTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport
    private static let t1400 = Date(timeIntervalSince1970: 1_778_421_600)
    private static let t1500 = t1400.addingTimeInterval(3_600)
    private static let t1300 = t1400.addingTimeInterval(-3_600)

    private static func makeLatencyResult(from: Date, to: Date, value: Double) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.latency",
            from: from,
            to: to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.latency",
                    type: .gauge,
                    points: [MetricPoint(timestamp: from, values: ["avg": value], count: 1)]
                )
            ]
        )
    }

    @Test("Non-finite metric baseline and fetch error emit warnings while keeping current lines intact")
    func nonFiniteAndFetchErrorEmitBaselineWarnings() {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            metric: "http.latency",
            aggregation: .avg,
            compare: .previousWindow
        )
        let doc = Fixtures.makeDocument(widgets: [widget])
        let window = DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        let primary = Self.makeLatencyResult(from: Self.t1400, to: Self.t1500, value: 100)

        let nanBaseline = Self.makeLatencyResult(from: Self.t1300, to: Self.t1400, value: .nan)
        if case .loaded(let model) = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: primary, previousWindow: nanBaseline),
            resolvedWindow: window
        ) {
            #expect(model.series.count == 1 && model.baselineSeries.isEmpty)
            #expect(model.baselineWarning?.contains("Baseline unavailable") == true)
        } else {
            Issue.record("Expected loaded current series with non-finite baseline warning")
        }

        if case .loaded(let model) = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: primary, previousWindow: nil),
            resolvedWindow: window,
            baselineError: .serverError(statusCode: 500, message: "boom")
        ) {
            #expect(model.series.count == 1 && model.baselineSeries.isEmpty)
            #expect(model.baselineWarning?.contains("Baseline unavailable") == true)
            #expect(model.accessibilitySummary.contains("Baseline unavailable"))
        } else {
            Issue.record("Expected loaded current series with baseline error warning")
        }
    }

    @Test("Truncated baseline log page emits warning without hiding current log series")
    func truncatedBaselineLogPageEmitsWarning() {
        let logWidget = Fixtures.makeWidget(type: .timeseries, compare: .previousWindow)
        let currentLogs = LogPage(
            logs: [
                LogRecord(
                    timestamp: Self.t1400.addingTimeInterval(30),
                    projectID: "api",
                    level: .error,
                    body: "boom"
                )
            ],
            hasMore: false
        )
        let truncatedBaseline = LogPage(
            logs: [
                LogRecord(
                    timestamp: Self.t1300.addingTimeInterval(30),
                    projectID: "api",
                    level: .error,
                    body: "old boom"
                )
            ],
            hasMore: true
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: logWidget,
            document: Fixtures.makeDocument(widgets: [logWidget]),
            data: .log(primary: currentLogs, previousWindow: truncatedBaseline, bucketStep: 60),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        if case .loaded(let model) = outcome {
            #expect(model.series.count == 1 && model.baselineSeries.isEmpty)
            #expect(model.baselineWarning?.contains("truncated") == true)
        } else {
            Issue.record("Expected loaded log series with truncated baseline warning")
        }
    }

    @Test("TimeSeriesWidgetView renders compact and regular heights with warning strip cleanly")
    @MainActor
    func timeSeriesWidgetViewRendersAcrossRowHeights() {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            title: "Latency",
            metric: "http.latency",
            aggregation: .avg,
            compare: .previousWindow
        )
        let primary = Self.makeLatencyResult(from: Self.t1400, to: Self.t1500, value: 110)
        let warningOutcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: primary, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500),
            baselineError: .serverError(statusCode: 500, message: "unavailable")
        )
        for rowHeight in [DashboardRowHeight.compact, .medium, .tall] {
            let view = TimeSeriesWidgetView(title: "Latency", rowHeight: rowHeight, outcome: warningOutcome)
            let controller = UIHostingController(rootView: view)
            controller.view.frame = CGRect(x: 0, y: 0, width: 320, height: 240)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            #expect(controller.sizeThatFits(in: CGSize(width: 320, height: 240)).height > 0)
        }
    }

    @Test("Sub-minute adjacent log window excludes boundary record before bucketing")
    func subMinuteLogBoundaryExcludesSharedRecordBeforeBucketing() throws {
        let currentFrom = Self.t1400.addingTimeInterval(30)
        let currentTo = Self.t1500.addingTimeInterval(30)
        let widget = Fixtures.makeWidget(type: .timeseries, compare: .previousWindow)
        let curLogs = LogPage(
            logs: [LogRecord(timestamp: currentFrom, projectID: "api", level: .error, body: "boundary")],
            hasMore: false
        )
        let prevLogs = LogPage(
            logs: [
                LogRecord(timestamp: Self.t1300.addingTimeInterval(45), projectID: "api", level: .error, body: "early"),
                LogRecord(timestamp: Self.t1400.addingTimeInterval(15), projectID: "api", level: .error, body: "late"),
                LogRecord(timestamp: currentFrom, projectID: "api", level: .error, body: "shared-boundary"),
            ],
            hasMore: false
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .log(primary: curLogs, previousWindow: prevLogs, bucketStep: 60),
            resolvedWindow: DashboardAbsoluteWindow(from: currentFrom, to: currentTo)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded log presentation")
            return
        }
        let points = try #require(model.baselineSeries.first?.allPoints)
        #expect(points.count == 2)
        #expect(points[0].originalTimestamp == Self.t1300 && points[0].value == 1)
        #expect(points[1].originalTimestamp == Self.t1400 && points[1].value == 1)
    }

    private static func makeGroupedLatencyResult(
        from: Date,
        to: Date,
        entries: [(service: String, values: [String: Double])]
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.latency",
            from: from,
            to: to,
            step: 60,
            series: entries.map { entry in
                MetricSeries(
                    name: "http.latency",
                    type: .distribution,
                    labels: ["service": entry.service],
                    points: [MetricPoint(timestamp: from, values: entry.values, count: 1)]
                )
            }
        )
    }

    @Test("Grouped baseline omitting requested aggregation on one group discards partial baseline with warning")
    func groupedMissingAggregationDiscardsPartialBaselineWithWarning() {
        let widget = Fixtures.makeWidget(
            type: .timeseries,
            metric: "http.latency",
            groupBy: ["service"],
            aggregation: .p95,
            compare: .previousWindow
        )
        let primary = Self.makeGroupedLatencyResult(
            from: Self.t1400,
            to: Self.t1500,
            entries: [("checkout", ["p95": 120]), ("auth", ["p95": 80])]
        )
        let baseline = Self.makeGroupedLatencyResult(
            from: Self.t1300,
            to: Self.t1400,
            entries: [("checkout", ["p95": 90]), ("auth", ["avg": 50])]
        )
        let outcome = TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(primary: primary, previousWindow: baseline),
            resolvedWindow: DashboardAbsoluteWindow(from: Self.t1400, to: Self.t1500)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation with baseline warning")
            return
        }
        #expect(model.series.count == 2 && model.baselineSeries.isEmpty)
        #expect(model.baselineWarning?.contains("Baseline unavailable") == true)
        #expect(model.baselineWarning?.contains("p95") == true)
    }
}
