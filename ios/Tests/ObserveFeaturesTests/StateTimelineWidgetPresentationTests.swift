// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("State Timeline Widget Presentation Builder")
struct StateTimelineWidgetPresentationTests {
    private static let baseStart = Date(timeIntervalSince1970: 1_700_000_000)

    private static let probeStateMap: [DashboardStateMapping] = [
        DashboardStateMapping(label: "Healthy", tone: .healthy, value: 1),
        DashboardStateMapping(label: "Maintenance", tone: .info, value: 2),
        DashboardStateMapping(label: "Down", tone: .critical, value: 0),
    ]

    private static let sloStateMap: [DashboardStateMapping] = [
        DashboardStateMapping(label: "Healthy", tone: .healthy, min: 99),
        DashboardStateMapping(label: "Degraded", tone: .warning, min: 95, max: 99),
        DashboardStateMapping(label: "Down", tone: .critical, max: 95),
    ]

    private static func makeWidget(
        metric: String? = "service.probe.status",
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        unit: String? = nil,
        stateMap: [DashboardStateMapping] = probeStateMap
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
            kind: .known(.stateTimeline),
            title: "Service availability",
            formula: formula,
            metric: metric,
            groupBy: metric != nil ? ["service"] : [],
            aggregation: aggregation,
            step: "1m",
            unit: unit,
            stateMap: stateMap
        )
    }

    private static func makeDocument(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "service-availability",
            title: "Service availability",
            project: "checkout-api",
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    @Test("Builds metric state timeline defaulting omitted agg to last with merged transitions and gaps")
    func buildsMetricStateTimelineWithDefaultLastAgg() throws {
        let widget = Self.makeWidget(aggregation: nil)
        let document = Self.makeDocument(widget: widget)
        let startTime = Self.baseStart
        let window = DashboardAbsoluteWindow(from: startTime, to: startTime.addingTimeInterval(240))
        let result = MetricQueryResult(
            name: "service.probe.status",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "service.probe.status",
                    type: .gauge,
                    labels: ["service": "checkout-api"],
                    points: [
                        MetricPoint(timestamp: startTime, values: ["last": 1], count: 1),
                        MetricPoint(timestamp: startTime.addingTimeInterval(60), values: ["last": 1], count: 1),
                        MetricPoint(timestamp: startTime.addingTimeInterval(180), values: ["last": 0], count: 1),
                    ],
                    summary: ["last": 0]
                )
            ]
        )

        let outcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: window
        )

        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }
        #expect(presentation.aggregation == .last)
        #expect(presentation.timeline.rows.count == 1)
        #expect(presentation.timeline.rows[0].intervals.count == 3)
        #expect(presentation.timeline.rows[0].intervals[0].duration == 120)
        #expect(presentation.timeline.rows[0].intervals[1].stateKind == .gap)
        let expectedDown: ObserveStateTimelineStateKind = .mapped(
            mappingIndex: 2,
            label: "Down",
            tone: .critical
        )
        #expect(presentation.timeline.rows[0].intervals[2].stateKind == expectedDown)
    }

    @Test("Builds formula state timeline with threshold bands and preserves formula nil gaps")
    func buildsFormulaStateTimelineWithNilGaps() throws {
        let widget = Self.makeWidget(metric: nil, formula: "success_rate", unit: "%", stateMap: Self.sloStateMap)
        let document = Self.makeDocument(widget: widget)
        let startTime = Self.baseStart
        let window = DashboardAbsoluteWindow(from: startTime, to: startTime.addingTimeInterval(240))
        let formulaResult = BatchFormulaResult(
            name: "success_rate",
            output: .series,
            series: [
                BatchMetricSeries(
                    labels: ["service": "checkout-api"],
                    points: [
                        BatchMetricPoint(timestamp: startTime, value: 99.5),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(60), value: 97.0),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(120), value: nil),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(180), value: 92.0),
                    ]
                )
            ]
        )
        let formulaData = DashboardFormulaWidgetData(
            from: window.from,
            to: window.to,
            step: 60,
            primary: formulaResult,
            sparkline: nil
        )

        let outcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(formulaData),
            resolvedWindow: window
        )

        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded formula presentation, got \(outcome)")
            return
        }
        let intervals = try #require(presentation.timeline.rows.first?.intervals)
        #expect(intervals.count == 4)
        #expect(intervals[0].stateKind == .mapped(mappingIndex: 0, label: "Healthy", tone: .healthy))
        #expect(intervals[1].stateKind == .mapped(mappingIndex: 1, label: "Degraded", tone: .warning))
        #expect(intervals[2].stateKind == .gap)
        #expect(intervals[3].stateKind == .mapped(mappingIndex: 2, label: "Down", tone: .critical))
    }

    @Test("Fails closed on non-finite sample, invalid state_map, and incompatible log payload")
    func failsClosedOnInvalidInputs() {
        let startTime = Self.baseStart
        let window = DashboardAbsoluteWindow(from: startTime, to: startTime.addingTimeInterval(120))
        let widget = Self.makeWidget()
        let document = Self.makeDocument(widget: widget)

        let nanResult = MetricQueryResult(
            name: "service.probe.status",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "service.probe.status",
                    type: .gauge,
                    labels: ["service": "checkout-api"],
                    points: [MetricPoint(timestamp: startTime, values: ["last": Double.nan], count: 1)],
                    summary: [:]
                )
            ]
        )
        let nanOutcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .metric(primary: nanResult, previousWindow: nil), resolvedWindow: window
        )
        guard case .dataError = nanOutcome else {
            Issue.record("Expected .dataError for NaN sample, got \(nanOutcome)")
            return
        }

        let logPage = LogPage(logs: [], nextCursor: nil, hasMore: false)
        let logOutcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget, document: document,
            data: .log(primary: logPage, previousWindow: nil, bucketStep: nil), resolvedWindow: window
        )
        guard case .dataError = logOutcome else {
            Issue.record("Expected .dataError for log payload, got \(logOutcome)")
            return
        }

        let invalidMapWidget = Self.makeWidget(stateMap: [])
        let invalidMapOutcome = StateTimelineWidgetPresentationBuilder.build(
            widget: invalidMapWidget, document: Self.makeDocument(widget: invalidMapWidget),
            data: .metric(primary: nanResult, previousWindow: nil), resolvedWindow: window
        )
        guard case .dataError = invalidMapOutcome else {
            Issue.record("Expected .dataError for empty state_map, got \(invalidMapOutcome)")
            return
        }
    }
}

extension StateTimelineWidgetPresentationTests {
    @Test("Fails closed when any returned metric point omits the requested aggregation")
    func failsClosedOnPartiallyMissingRequestedAggregation() {
        let startTime = Self.baseStart
        let window = DashboardAbsoluteWindow(from: startTime, to: startTime.addingTimeInterval(120))
        let widget = Self.makeWidget(aggregation: .last)
        let document = Self.makeDocument(widget: widget)

        let partialResult = MetricQueryResult(
            name: "service.probe.status",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "service.probe.status",
                    type: .gauge,
                    labels: ["service": "checkout-api"],
                    points: [
                        MetricPoint(timestamp: startTime, values: ["last": 1], count: 1),
                        MetricPoint(timestamp: startTime.addingTimeInterval(60), values: ["avg": 0], count: 1),
                    ],
                    summary: ["last": 1]
                )
            ]
        )

        let outcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: partialResult, previousWindow: nil),
            resolvedWindow: window
        )
        guard case .dataError(let title, _) = outcome else {
            Issue.record("Expected .dataError when a returned point omits requested 'last' key, got \(outcome)")
            return
        }
        #expect(title.contains("last"))
    }

    @Test("Preserves full-window No data gap interval for grouped formula series whose points are all nil")
    func preservesFullWindowGapRowForAllNilFormulaSeries() throws {
        let widget = Self.makeWidget(metric: nil, formula: "success_rate", unit: "%", stateMap: Self.sloStateMap)
        let document = Self.makeDocument(widget: widget)
        let startTime = Self.baseStart
        let window = DashboardAbsoluteWindow(from: startTime, to: startTime.addingTimeInterval(240))
        let formulaResult = BatchFormulaResult(
            name: "success_rate",
            output: .series,
            series: [
                BatchMetricSeries(
                    labels: ["service": "checkout-api"],
                    points: [
                        BatchMetricPoint(timestamp: startTime, value: nil),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(60), value: nil),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(120), value: nil),
                        BatchMetricPoint(timestamp: startTime.addingTimeInterval(180), value: nil),
                    ]
                )
            ]
        )
        let formulaData = DashboardFormulaWidgetData(
            from: window.from,
            to: window.to,
            step: 60,
            primary: formulaResult,
            sparkline: nil
        )

        let outcome = StateTimelineWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .formula(formulaData),
            resolvedWindow: window
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected .loaded full-window gap row for all-nil formula series, got \(outcome)")
            return
        }
        #expect(presentation.timeline.rows.count == 1)
        let row = try #require(presentation.timeline.rows.first)
        #expect(row.label == "checkout-api")
        #expect(row.intervals.count == 1)
        #expect(row.intervals[0].stateKind == .gap)
        #expect(row.intervals[0].start == window.from)
        #expect(row.intervals[0].end == window.to)
        #expect(row.intervals[0].duration == 240)
        #expect(presentation.timeline.legendItems.contains { $0.stateKind == .gap })
    }
}
