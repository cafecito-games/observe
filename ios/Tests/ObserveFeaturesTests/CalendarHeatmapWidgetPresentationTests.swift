// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("CalendarHeatmapWidgetPresentationBuilder Calendar Boundaries")
struct CalendarHeatmapWidgetPresentationTests {
    private func date(_ iso: String) throws -> Date {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        return try #require(formatter.date(from: iso))
    }

    private func makeWidget(
        aggregation: MetricAggregation? = .sum,
        timeZone: String? = nil,
        weekStart: DashboardWeekStart? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0),
            kind: .known(.calendarHeatmap),
            title: "Daily activity",
            metric: "incidents.total",
            aggregation: aggregation,
            timeZone: timeZone,
            weekStart: weekStart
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

    @Test("Handles leap day 2024-02-29 and non-leap February rollover accurately")
    func handlesLeapDayAndNonLeapRollover() throws {
        let widget = makeWidget(aggregation: .sum, timeZone: "UTC")
        let document = makeDocument(widget: widget)

        let leapFrom = try date("2024-02-28T00:00:00Z")
        let leapTo = try date("2024-03-01T23:59:59Z")
        let leapPoints = [
            MetricPoint(timestamp: try date("2024-02-28T00:00:00Z"), values: ["sum": 10], count: 1),
            MetricPoint(timestamp: try date("2024-02-29T00:00:00Z"), values: ["sum": 20], count: 1),
            MetricPoint(timestamp: try date("2024-03-01T00:00:00Z"), values: ["sum": 30], count: 1),
        ]
        let leapResult = MetricQueryResult(
            name: "incidents.total",
            from: leapFrom,
            to: leapTo,
            step: 86_400,
            series: [MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: [:], points: leapPoints)]
        )
        let leapOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: leapResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: leapFrom, to: leapTo)
        )
        guard case .loaded(let leapPresentation) = leapOutcome else {
            Issue.record("Expected loaded leap presentation")
            return
        }
        #expect(
            leapPresentation.calendarModel.inRangeCells.map(\.dayKey.description) == [
                "2024-02-28", "2024-02-29", "2024-03-01",
            ])

        let nonLeapFrom = try date("2025-02-28T00:00:00Z")
        let nonLeapTo = try date("2025-03-01T23:59:59Z")
        let nonLeapResult = MetricQueryResult(
            name: "incidents.total", from: nonLeapFrom, to: nonLeapTo, step: 86_400, series: []
        )
        let nonLeapOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: nonLeapResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: nonLeapFrom, to: nonLeapTo)
        )
        guard case .loaded(let nonLeapPresentation) = nonLeapOutcome else {
            Issue.record("Expected loaded non-leap presentation")
            return
        }
        #expect(
            nonLeapPresentation.calendarModel.inRangeCells.map(\.dayKey.description) == [
                "2025-02-28", "2025-03-01",
            ])
    }

    @Test("Preserves week alignment and emits year-qualified month label across year rollover")
    func handlesYearRolloverWithYearQualifiedMonthHeader() throws {
        let widget = makeWidget(aggregation: .sum, timeZone: "UTC", weekStart: .monday)
        let document = makeDocument(widget: widget)
        let from = try date("2025-12-29T00:00:00Z")
        let to = try date("2026-01-11T23:59:59Z")
        let result = MetricQueryResult(name: "incidents.total", from: from, to: to, step: 86_400, series: [])

        let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: from, to: to)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded year rollover presentation")
            return
        }
        let model = presentation.calendarModel
        #expect(model.weeks.allSatisfy { $0.cells.count == 7 })
        #expect(model.inRangeCells.first?.dayKey.description == "2025-12-29")
        #expect(model.inRangeCells.last?.dayKey.description == "2026-01-11")
        #expect(model.monthHeaders.map(\.label).contains("Dec"))
        #expect(model.monthHeaders.map(\.label).contains("Jan '26"))
    }

    @Test("Spring-forward DST (23h) maps all 23 hours into one date with exact rate")
    func handlesSpringForwardDST() throws {
        let widget = makeWidget(aggregation: .rate, timeZone: "America/New_York")
        let document = makeDocument(widget: widget)

        let springFrom = try date("2026-03-08T05:00:00Z")
        let springEnd = try date("2026-03-09T04:00:00Z")
        let springPoints: [MetricPoint] = (0..<23).map { hour in
            MetricPoint(
                timestamp: springFrom.addingTimeInterval(TimeInterval(hour * 3_600)),
                values: ["rate": 2.0],
                count: 1
            )
        }
        let springResult = MetricQueryResult(
            name: "incidents.total",
            from: springFrom,
            to: springEnd,
            step: 3_600,
            series: [
                MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: [:], points: springPoints)
            ]
        )
        let springOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: springResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: springFrom, to: springEnd.addingTimeInterval(-1))
        )
        guard case .loaded(let presentation) = springOutcome else {
            Issue.record("Expected loaded spring-forward presentation")
            return
        }
        let days = presentation.calendarModel.inRangeCells
        #expect(days.map(\.dayKey.description) == ["2026-03-08"])
        let expectedRate = 23.0 * 2.0 * 3_600.0 / 82_799.0
        #expect(abs((days[0].state.numericValue ?? 0) - expectedRate) < 1e-6)
    }

    @Test("Fall-back DST (25h) merges repeated 01:00 hours into one date without duplicates")
    func handlesFallBackDST() throws {
        let widget = makeWidget(aggregation: .sum, timeZone: "America/New_York")
        let document = makeDocument(widget: widget)

        let fallFrom = try date("2026-11-01T04:00:00Z")
        let fallEnd = try date("2026-11-02T05:00:00Z").addingTimeInterval(-1)
        let fallPoints = [
            MetricPoint(timestamp: try date("2026-11-01T05:00:00Z"), values: ["sum": 11], count: 1),
            MetricPoint(timestamp: try date("2026-11-01T06:00:00Z"), values: ["sum": 17], count: 1),
        ]
        let fallResult = MetricQueryResult(
            name: "incidents.total",
            from: fallFrom,
            to: fallEnd,
            step: 3_600,
            series: [MetricSeries(name: "incidents.total", type: .counter, unit: nil, labels: [:], points: fallPoints)]
        )
        let fallOutcome = CalendarHeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: fallResult, previousWindow: nil),
            resolvedWindow: DashboardAbsoluteWindow(from: fallFrom, to: fallEnd)
        )
        guard case .loaded(let presentation) = fallOutcome else {
            Issue.record("Expected loaded fall-back presentation")
            return
        }
        let days = presentation.calendarModel.inRangeCells
        #expect(days.map(\.dayKey.description) == ["2026-11-01"])
        #expect(days[0].state.numericValue == 28.0)
    }
}
