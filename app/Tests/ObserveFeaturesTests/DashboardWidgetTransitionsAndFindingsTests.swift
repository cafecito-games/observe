// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Widget Transitions, Unsupported Widgets, and Server Findings (#244)")
struct DashboardWidgetTransitionTests {
    @Test("Destructive widget type switch discloses losses and preserves or discards unknown keys")
    func widgetTypeSwitchPreservesOrDiscardsUnknownFields() throws {
        let session = try DashboardEditSession(rawJSON: Self.statWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        let plan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .note))
        #expect(plan.requiresConfirmation)
        #expect(plan.hasUnknownFields)
        #expect(plan.unknownFieldKeys == ["x_future_opt"])
        #expect(plan.knownFieldsToRemove.contains(.metric))
        #expect(plan.knownFieldsToRemove.contains(.aggregation))
        #expect(plan.knownFieldsToRemove.contains(.compare))
        #expect(plan.knownFieldsToRemove.contains(.sparkline))

        try session.switchWidgetType(id: widgetID, to: .note, unknownFieldsPolicy: .preserveUnknown)
        let noteWidget = try #require(session.widget(id: widgetID))
        #expect(noteWidget.kind == .known(.note))
        #expect(noteWidget.title == "Latency")
        #expect(noteWidget.span == 6)
        #expect(noteWidget.metric == nil)
        #expect(noteWidget.sparkline == false)
        #expect(noteWidget.markdown == DashboardEditSession.starterNoteMarkdown)
        #expect(noteWidget.unknownFields["x_future_opt"] == .string("keep-me"))

        try session.switchWidgetType(id: widgetID, to: .alertStatus, unknownFieldsPolicy: .discardUnknown)
        let alertWidget = try #require(session.widget(id: widgetID))
        #expect(alertWidget.kind == .known(.alertStatus))
        #expect(alertWidget.markdown == nil)
        #expect(alertWidget.unknownFields.isEmpty)
        #expect(alertWidget.rawObject["x_future_opt"] == nil)
    }

    @Test("Input-mode switch discloses populated fields and clears group_by for formulas")
    func inputModeSwitchDisclosureAndAtomicity() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "mode-switch", title: "Modes")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setGroupBy(["service"])
            mutation.setWhereFilters(["env": "prod"])
        }

        let plan = try #require(session.planWidgetInputModeSwitch(widgetID: statID, to: .formula))
        #expect(plan.requiresConfirmation)
        #expect(plan.fieldsToClear.contains(.metric))
        #expect(plan.fieldsToClear.contains(.groupBy))
        #expect(plan.fieldsToClear.contains(.whereFilters))

        try session.applyWidgetInputModeSwitch(id: statID, to: .formula)
        let updated = try #require(session.widget(id: statID))
        #expect(updated.source == nil)
        #expect(updated.metric == nil)
        #expect(updated.groupBy.isEmpty)
        #expect(updated.whereFilters.isEmpty)
    }

    @Test("Switching away from histogram discloses and clears histogram_mode cleanly")
    func switchingAwayFromHistogramClearsHistogramMode() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "hist-switch", title: "Hist Switch")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let histogramID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .histogram), intoRow: rowID)
        try session.updateWidget(id: histogramID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.latency_ms")
            mutation.setHistogramMode(.cdf)
        }

        let plan = try #require(session.planWidgetTypeSwitch(widgetID: histogramID, to: .timeseries))
        #expect(plan.requiresConfirmation)
        #expect(plan.knownFieldsToRemove.contains(.histogramMode))

        try session.switchWidgetType(id: histogramID, to: .timeseries)
        let transitioned = try #require(session.widget(id: histogramID))
        #expect(transitioned.kind == .known(.timeseries))
        #expect(transitioned.histogramMode == nil)
        #expect(transitioned.rawObject["histogram_mode"] == nil)
    }

    @Test("Unsupported widget inspector exposes read-only summary and never coerces to a known type")
    func unsupportedWidgetSummaryAndRejection() throws {
        let session = try DashboardEditSession(rawJSON: Self.unsupportedWidgetJSON, origin: .newBoard)
        let widget = try #require(session.draft.sections[0].rows[0].widgets.first)

        #expect(widget.isUnsupported)
        #expect(session.planWidgetTypeSwitch(widgetID: widget.id, to: .stat) == nil)
        #expect(throws: DashboardEditError.self) {
            try session.switchWidgetType(id: widget.id, to: .stat)
        }

        let summary = DashboardUnsupportedWidgetSummary(widget: widget, resolvedSpan: 8)
        #expect(summary.rawType == "sankey_v2")
        #expect(summary.title == "Traffic Flow")
        #expect(summary.resolvedSpan == 8)
        #expect(summary.rawFieldCount == 5)
        #expect(summary.preservedFieldKeys == ["source_field", "target_field"])
    }

    @Test("Server dry-run finding navigator maps board, variable, query, formula, widget, and fallback paths")
    func serverValidationFindingNavigation() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "findings", title: "Findings")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let varID = try session.addVariable(name: "env", values: ["prod"], defaultValue: "prod")
        let queryID = try session.addNamedQuery(name: "reqs") { $0.setMetric("http.requests") }
        let formulaID = try session.addNamedFormula(name: "rate", expression: "reqs * 100")
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)

        let navigator = DashboardValidationFindingNavigator()
        navigator.setFindings(Self.sampleServerFindings, in: session)

        #expect(navigator.mappedFindings.count == 7)
        #expect(navigator.statusSummary == "Error 1 of 7")
        #expect(navigator.focusedTarget == .boardField("range"))

        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .glanceField("dim_after"))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .variableField(id: varID, field: "default"))
        #expect(session.selection == .variable(varID))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .namedQueryField(id: queryID, field: "metric"))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .namedFormulaField(id: formulaID, field: "expression"))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .widgetField(id: statID, field: .colourBy))

        let fallback = navigator.navigateNext(in: session)
        #expect(fallback?.isRepresentedByControl == false)
        #expect(fallback?.target == .rawFallback(selection: .widget(statID), rawFieldPath: "future_unrepresented_key"))

        navigator.navigateNext(in: session)
        #expect(navigator.currentIndex == 0)
        navigator.navigatePrevious(in: session)
        #expect(navigator.currentIndex == 6)
    }

    @Test("Finding mapper routes unrepresented row span, section id, and forbidden widget fields to rawFallback")
    func unrepresentedFieldsRouteToRawFallback() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "fallback-map", title: "Fallback Map")
        let sectionID = session.draft.sections[0].id
        let rowID = session.draft.sections[0].rows[0].id
        let noteID = session.draft.sections[0].rows[0].widgets[0].id

        let rowSpan = DashboardValidationFindingMapper.map(
            DashboardValidationFinding(sectionID: "overview", rowIndex: 0, field: "span", message: "sum > 12"),
            in: session.draft
        )
        #expect(!rowSpan.isRepresentedByControl)
        #expect(rowSpan.target == .rawFallback(selection: .row(rowID), rawFieldPath: "span"))

        let rowHeight = DashboardValidationFindingMapper.map(
            DashboardValidationFinding(sectionID: "overview", rowIndex: 0, field: "height", message: "bad height"),
            in: session.draft
        )
        #expect(rowHeight.isRepresentedByControl)
        #expect(rowHeight.target == .rowField(id: rowID, field: "height"))

        let sectionIDFinding = DashboardValidationFindingMapper.map(
            DashboardValidationFinding(sectionID: "overview", field: "id", message: "duplicate section id"),
            in: session.draft
        )
        #expect(!sectionIDFinding.isRepresentedByControl)
        #expect(sectionIDFinding.target == .rawFallback(selection: .section(sectionID), rawFieldPath: "id"))

        let forbiddenMetricOnNote = DashboardValidationFindingMapper.map(
            DashboardValidationFinding(
                sectionID: "overview",
                rowIndex: 0,
                widgetIndex: 0,
                field: "metric",
                message: "note widgets do not accept metric"
            ),
            in: session.draft
        )
        #expect(!forbiddenMetricOnNote.isRepresentedByControl)
        #expect(forbiddenMetricOnNote.target == .rawFallback(selection: .widget(noteID), rawFieldPath: "metric"))
    }

    @Test("Meter style maps server validation findings to .style and clears cleanly on meter -> stat transition")
    func meterStyleFindingMappingAndTransitionClear() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "meter-style", title: "Meter Style")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let meterID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .meter), intoRow: rowID)
        try session.updateWidget(id: meterID) { mutation in
            mutation.setTitle("Connection pool")
            mutation.setSource(.metrics)
            mutation.setMetric("db.pool.connections.acquired")
            mutation.setAggregation(.last)
            try mutation.setOf(20)
            mutation.setStyle(.radial)
            mutation.setUnit("conns")
        }

        let styleFinding = DashboardValidationFindingMapper.map(
            DashboardValidationFinding(
                sectionID: "overview",
                rowIndex: 0,
                widgetIndex: 1,
                field: "style",
                message: "unsupported meter style"
            ),
            in: session.draft
        )
        #expect(styleFinding.isRepresentedByControl)
        #expect(styleFinding.target == .widgetField(id: meterID, field: .style))

        let plan = try #require(session.planWidgetTypeSwitch(widgetID: meterID, to: .stat))
        #expect(plan.requiresConfirmation)
        #expect(plan.knownFieldsToRemove.contains(.of))
        #expect(plan.knownFieldsToRemove.contains(.style))

        try session.switchWidgetType(id: meterID, to: .stat, unknownFieldsPolicy: .preserveUnknown)
        let converted = try #require(session.widget(id: meterID))
        #expect(converted.kind == .known(.stat))
        #expect(converted.of == nil)
        #expect(converted.style == nil)
        #expect(converted.rawObject["style"] == nil)
        #expect(converted.unit == "conns")
        #expect(converted.metric == "db.pool.connections.acquired")
    }
}

extension DashboardWidgetTransitionTests {
    private static let statWithUnknownJSON = Data(
        """
        {
          "version": 1, "dashboard": "type-switch", "title": "Type Switch",
          "sections": [{
            "id": "overview", "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "stat", "title": "Latency", "span": 6,
                "source": "metrics", "metric": "http.duration", "agg": "p95",
                "unit": "ms", "compare": "previous_window", "sparkline": true,
                "x_future_opt": "keep-me"
              }]
            }]
          }]
        }
        """.utf8
    )

    private static let unsupportedWidgetJSON = Data(
        """
        {
          "version": 1, "dashboard": "future-board", "title": "Future Board",
          "sections": [{
            "id": "overview", "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "sankey_v2", "title": "Traffic Flow", "span": 8,
                "source_field": "edge", "target_field": "api"
              }]
            }]
          }]
        }
        """.utf8
    )

    private static let sampleServerFindings: [DashboardValidationFinding] = [
        DashboardValidationFinding(field: "range", message: "invalid range"),
        DashboardValidationFinding(field: "glance.dim_after", message: "invalid clock time"),
        DashboardValidationFinding(field: "variables[0].default", message: "invalid default"),
        DashboardValidationFinding(field: "queries.reqs.metric", message: "missing metric"),
        DashboardValidationFinding(field: "formulas.rate", message: "operand mismatch"),
        DashboardValidationFinding(
            sectionID: "overview", rowIndex: 0, widgetIndex: 1,
            field: "colour_by.critical_above", message: "critical_above < warn_above"
        ),
        DashboardValidationFinding(
            sectionID: "overview", rowIndex: 0, widgetIndex: 1,
            field: "future_unrepresented_key", message: "unknown server field"
        ),
    ]
}
