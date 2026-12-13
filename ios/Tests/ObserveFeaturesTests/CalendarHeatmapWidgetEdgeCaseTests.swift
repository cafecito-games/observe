// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("CalendarHeatmapWidgetPresentationBuilder States, Logs & Fail-Closed")
struct CalendarHeatmapWidgetEdgeCaseTests {
    private func date(_ iso: String) throws -> Date {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        return try #require(formatter.date(from: iso))
    }

    private func makeWidget(
        metric: String? = "incidents.total",
        source: DashboardQuerySource? = nil,
        aggregation: MetricAggregation? = .sum,
        timeZone: String? = "UTC",
        weekStart: DashboardWeekStart? = nil,
        colourScale: DashboardColourScale? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0),
            kind: .known(.calendarHeatmap),
            title: "Daily activity",
            source: source,
            metric: metric,
            aggregation: aggregation,
            timeZone: timeZone,
            weekStart: weekStart,
            colourScale: colourScale
        )
    }

    private func makeDocument(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "daily-activity",
            title: "Daily activity",
            range: "720h",
            sections: [
                DashboardSection(
                    id: "activity",
                    title: "Activity",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    @Test("Marks partial boundary days, computes exact rate over coveredSeconds, and distinguishes 4 cell states")
    func distinguishesCellStatesAndPartialBoundaryDays() throws {
        let widget = makeWidget(aggregation: .rate, timeZone: "UTC", weekStart: .sunday, colourScale: .severity)
        let from = try date("2026-03-01T12:00:00Z")
        let to = try date("2026-03-04T06:00:00Z")
        let points = [
            // 1h bucket of 4.0/s on Mar 1 (12h covered -> daily rate 4*3600 / 43200 = 1/3).
            MetricPoint(timestamp: try date("2026-03-01T15:00:00Z"), values: ["rate": 4.0], count: 1),
            // Negative zero normalizes to .zero on Mar 2.
            MetricPoint(timestamp: try date("2026-03-02T00:00:00Z"), values: ["rate": -0.0], count: 1),
            // 1h bucket of 6.0/s on Mar 4 (6h covered -> daily rate 6*3600 / 21600 = 1.0).
            MetricPoint(timestamp: try date("2026-03-04T02:00:00Z"), values: ["rate": 6.0], count: 1),
        ]
        let result = MetricQueryResult(
            name: "incidents.total",
            from: from,
            to: to,
            step: 3_600,
            series: [MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: [:], points: points)]
        )
        let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: makeDocument(widget: widget),
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: from, to: to)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation")
            return
        }
        let model = presentation.calendarModel
        #expect(model.weekStart == .sunday && model.colourScale == .severity)
        #expect(model.activeDayCount == 2 && model.zeroDayCount == 1 && model.missingDayCount == 1)
        #expect(model.weeks.first?.cells.contains { $0.state == .outOfRange } == true)

        let inRange = model.inRangeCells
        #expect(inRange[0].isPartial && inRange[0].partialCoverageSummary == "Partial day (12:00–24:00)")
        #expect(abs((inRange[0].state.numericValue ?? 0) - (1.0 / 3.0)) < 1e-6)
        #expect(!inRange[1].isPartial && inRange[1].state == .zero)
        #expect(!inRange[2].isPartial && inRange[2].state == .missing && inRange[2].missingLabel == "No data")
        #expect(inRange[3].isPartial && inRange[3].partialCoverageSummary == "Partial day (00:00–06:00)")
        #expect(abs((inRange[3].state.numericValue ?? 0) - 1.0) < 1e-6)
    }

    @Test("Builds log-backed batch series with No matching logs label and skips nil gaps")
    func buildsLogBackedBatchSeries() throws {
        let widget = makeWidget(metric: nil, source: .logs, aggregation: nil, timeZone: "Asia/Kolkata")
        let from = try date("2026-03-31T18:30:00Z")
        let to = try date("2026-04-02T18:29:59Z")
        let formulaResult = BatchFormulaResult(
            name: "daily_logs",
            output: .series,
            series: [
                BatchMetricSeries(
                    labels: [:],
                    points: [
                        BatchMetricPoint(timestamp: try date("2026-03-31T18:30:00Z"), value: 7),
                        BatchMetricPoint(timestamp: try date("2026-03-31T19:00:00Z"), value: 5),
                        BatchMetricPoint(timestamp: try date("2026-04-01T19:00:00Z"), value: nil),
                    ]
                )
            ]
        )
        let formulaData = DashboardFormulaWidgetData(from: from, to: to, step: 1_800, primary: formulaResult)

        let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: makeDocument(widget: widget),
            data: .formula(formulaData),
            resolvedWindow: DashboardAbsoluteWindow(from: from, to: to)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded log batch presentation")
            return
        }
        let inRange = presentation.calendarModel.inRangeCells
        #expect(inRange.map(\.dayKey.description) == ["2026-04-01", "2026-04-02"])
        #expect(inRange[0].state.numericValue == 12)
        #expect(inRange[1].state == .missing && inRange[1].missingLabel == "No matching logs")
    }

    @Test("Fails closed to .dataError on negative, non-finite, and missing-aggregation samples")
    func failsClosedOnInvalidMetricSamples() throws {
        let widget = makeWidget(aggregation: .sum, timeZone: "UTC")
        let document = makeDocument(widget: widget)
        let from = try date("2026-03-01T00:00:00Z")
        let to = try date("2026-03-02T23:59:59Z")
        let window = DashboardAbsoluteWindow(from: from, to: to)

        let badPoints: [MetricPoint] = [
            MetricPoint(timestamp: from, values: ["sum": -3], count: 1),
            MetricPoint(timestamp: from, values: ["sum": .nan], count: 1),
            MetricPoint(timestamp: from, values: ["sum": .infinity], count: 1),
            MetricPoint(timestamp: from, values: ["avg": 12], count: 1),
        ]

        for point in badPoints {
            let result = MetricQueryResult(
                name: "incidents.total",
                from: from,
                to: to,
                step: 86_400,
                series: [MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: [:], points: [point])]
            )
            let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                data: .metric(primary: result, previousWindow: nil),
                resolvedWindow: window
            )
            if case .dataError = outcome {
            } else {
                Issue.record("Expected .dataError for malformed point \(point.values)")
            }
        }
    }

    @Test("Fails closed to .dataError on multi-series payloads and inverted windows")
    func failsClosedOnMultiSeriesAndInvertedWindow() throws {
        let widget = makeWidget(aggregation: .sum, timeZone: "UTC")
        let document = makeDocument(widget: widget)
        let from = try date("2026-03-01T00:00:00Z")
        let to = try date("2026-03-02T23:59:59Z")

        let multiSeriesResult = MetricQueryResult(
            name: "incidents.total",
            from: from,
            to: to,
            step: 86_400,
            series: [
                MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: ["env": "prod"], points: []),
                MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: ["env": "stage"], points: []),
            ]
        )
        let multiOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: multiSeriesResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: from, to: to)
        )
        if case .dataError = multiOutcome {
        } else {
            Issue.record("Expected .dataError for multi-series payload")
        }

        let emptyResult = MetricQueryResult(name: "m", from: from, to: to, step: 86_400, series: [])
        let invertedOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: emptyResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: to, to: from)
        )
        if case .dataError = invertedOutcome {
        } else {
            Issue.record("Expected .dataError for inverted window")
        }
    }
}
