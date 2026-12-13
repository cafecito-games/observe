// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Table Editor, Refactoring, YAML Round-Trip & SwiftUI Hosting")
@MainActor
struct DashboardTableEditorAndUITests {
    @Test("Safe rename of named query and named formula atomically rewrites table columns")
    func safeRenameRewritesTableColumns() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        let session = try DashboardEditSession(publishedRecord: record)

        let rpsQueryID = try #require(session.draft.queries.first { $0.name == "rps_by_svc" }?.id)
        try session.renameNamedQuerySafely(id: rpsQueryID, to: "requests_by_svc")

        let errorFormulaID = try #require(session.draft.formulas.first { $0.name == "error_rate" }?.id)
        try session.renameNamedFormulaSafely(id: errorFormulaID, to: "http_error_pct")

        let widget = try #require(session.draft.sections.first?.rows.first?.widgets.first)
        #expect(widget.columns[0].query == "requests_by_svc")
        #expect(widget.columns[1].formula == "http_error_pct")
        #expect(
            session.draft.formulas.first { $0.name == "http_error_pct" }?.expression.contains("requests_by_svc") == true
        )

        let compiled = try session.compile()
        let compiledWidget = try #require(compiled.document.sections.first?.rows.first?.widgets.first)
        #expect(compiledWidget.columns[0].query == "requests_by_svc")
        #expect(compiledWidget.columns[1].formula == "http_error_pct")
    }

    @Test("YAML emit and parse round-trip preserves all table options and unknown sibling fields")
    func yamlRoundTripPreservesTableOptionsAndUnknownFields() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        let session = try DashboardEditSession(publishedRecord: record)
        let compiled = try session.compile()

        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(emittedYAML.contains("type: table"))
        #expect(emittedYAML.contains("columns:"))
        #expect(emittedYAML.contains("sort:"))
        #expect(emittedYAML.contains("direction: desc"))
        #expect(emittedYAML.contains("sparkline: true"))

        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        let reparsedDoc = try ObserveWireDecoder.decodeDashboardDocument(from: reparsedJSON)
        #expect(reparsedDoc.sections == compiled.document.sections)
    }

    @Test("Local inspector validation flags incompatible group_by, duplicate IDs, and missing sort column")
    func inspectorValidationCatchesTableErrors() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "table-val", title: "Table Val")
        let sectionID = session.draft.sections[0].id
        _ = try session.addNamedQuery(name: "rps") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setGroupBy(["service", "region"])
        }
        _ = try session.addNamedQuery(name: "svc_only") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.errors")
            mutation.setGroupBy(["service"])
        }

        let tableDraft = DashboardWidgetDraft.makeKnown(type: .table)
        _ = try session.addRow(inSection: sectionID, height: .tall, widget: tableDraft)
        let tableID = tableDraft.id
        try session.updateWidget(id: tableID) { mutation in
            try mutation.setColumns([
                DashboardTableColumnDraft(columnID: "rps", label: "RPS", query: "rps"),
                DashboardTableColumnDraft(columnID: "rps", label: "Dup", query: "svc_only"),
            ])
            try mutation.setSort(DashboardTableSortDraft(column: "unknown_col", direction: .asc))
        }

        let widget = try #require(session.widget(id: tableID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diagnostics.contains { $0.field == "columns[1].id" })
        #expect(diagnostics.contains { $0.field == "columns[1].query" })
        #expect(diagnostics.contains { $0.field == "sort.column" })
    }

    @Test("Switching widget type away from table discloses and clears columns and sort")
    func typeSwitchAwayFromTableClearsTableFields() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        let session = try DashboardEditSession(publishedRecord: record)
        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)
        let plan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .stat))
        #expect(plan.knownFieldsToRemove.contains(.columns))
        #expect(plan.knownFieldsToRemove.contains(.sort))

        try session.switchWidgetType(id: widgetID, to: .stat)
        let switched = try #require(session.widget(id: widgetID))
        #expect(switched.columns.isEmpty)
        #expect(switched.sort == nil)
    }

    @Test("Formula mode stays active with zero named formulas and when clearing expression text")
    func formulaModeStaysActiveWithoutNamedFormulasAndOnClear() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "inline-formula", title: "Inline Formula")
        let sectionID = session.draft.sections[0].id
        #expect(session.draft.formulas.isEmpty)

        var tableDraft = DashboardWidgetDraft.makeKnown(type: .table)
        tableDraft.columns = [DashboardTableColumnDraft(columnID: "err_rate", label: "Error %", query: "rps")]
        _ = try session.addRow(inSection: sectionID, height: .tall, widget: tableDraft)
        let inspector = DashboardWidgetInspectorView(session: session, widgetID: tableDraft.id)

        let beforeSwitch = try #require(session.widget(id: tableDraft.id))
        inspector.setTableColumnFormulaMode(in: beforeSwitch, at: 0, useFormula: true)

        let inFormulaMode = try #require(session.widget(id: tableDraft.id))
        #expect(inFormulaMode.columns[0].query == nil)
        #expect(inFormulaMode.columns[0].formula == "")

        inspector.setTableColumnFormulaText(in: inFormulaMode, at: 0, text: "errors / rps * 100")
        let withExpression = try #require(session.widget(id: tableDraft.id))
        #expect(withExpression.columns[0].formula == "errors / rps * 100")
        let compiledWithExpr = try session.compile()
        #expect(compiledWithExpr.document.sections[0].rows[1].widgets[0].columns[0].formula == "errors / rps * 100")

        inspector.setTableColumnFormulaText(in: withExpression, at: 0, text: "")
        let afterClear = try #require(session.widget(id: tableDraft.id))
        #expect(afterClear.columns[0].formula == "")
        #expect(afterClear.columns[0].formula != nil)
        let compiledCleared = try session.compile()
        #expect(compiledCleared.document.sections[0].rows[1].widgets[0].columns[0].formula == nil)
    }

    @Test("Table column inspector configures, edits, and clears warn_below and critical_below thresholds")
    func tableColumnInspectorConfiguresBelowThresholds() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        let session = try DashboardEditSession(publishedRecord: record)
        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)
        let inspector = DashboardWidgetInspectorView(session: session, widgetID: widgetID)

        let initialWidget = try #require(session.widget(id: widgetID))
        let belowDraft = DashboardColourThresholdsDraft(warnBelow: 99.5, criticalBelow: 95.0)
        inspector.setTableColumnThresholds(in: initialWidget, at: 0, thresholds: belowDraft)

        let compiledSet = try session.compile()
        let compiledColour = try #require(
            compiledSet.document.sections[0].rows[0].widgets[0].columns[0].colourBy
        )
        #expect(compiledColour.warnBelow == 99.5)
        #expect(compiledColour.criticalBelow == 95.0)
        #expect(compiledColour.warnAbove == nil && compiledColour.criticalAbove == nil)

        let editedWidget = try #require(session.widget(id: widgetID))
        inspector.setTableColumnThresholds(
            in: editedWidget,
            at: 0,
            thresholds: DashboardColourThresholdsDraft(warnBelow: 99.0, criticalBelow: 90.0)
        )
        let compiledEdited = try session.compile()
        #expect(compiledEdited.document.sections[0].rows[0].widgets[0].columns[0].colourBy?.warnBelow == 99.0)
        #expect(compiledEdited.document.sections[0].rows[0].widgets[0].columns[0].colourBy?.criticalBelow == 90.0)

        let clearWidget = try #require(session.widget(id: widgetID))
        inspector.setTableColumnThresholds(in: clearWidget, at: 0, thresholds: nil)
        let compiledCleared = try session.compile()
        #expect(compiledCleared.document.sections[0].rows[0].widgets[0].columns[0].colourBy == nil)
    }

    @Test("TableWidgetView and DashboardWidgetInspectorView host cleanly in compact and regular layouts")
    func hostsTableWidgetAndInspectorInCompactAndRegularLayouts() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        let widget = try #require(record.document.sections.first?.rows.first?.widgets.first)
        let (window, tableData) = Self.makeSampleTableData()

        for (isCompact, size) in [(true, CGSize(width: 360, height: 320)), (false, CGSize(width: 820, height: 320))] {
            let view = TableWidgetView(
                title: "Service health",
                widget: widget,
                document: record.document,
                widgetPlan: nil,
                data: tableData,
                resolvedWindow: window,
                isCompactWidth: isCompact,
                onOpenMetricScope: { _ in }
            )
            let controller = UIHostingController(rootView: view)
            controller.view.frame = CGRect(origin: .zero, size: size)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            #expect(controller.view.bounds.size == size)
        }

        let session = try DashboardEditSession(publishedRecord: record)
        let tableWidgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)
        let inspector = DashboardWidgetInspectorView(session: session, widgetID: tableWidgetID)
        let inspectorController = UIHostingController(rootView: ScrollView { inspector })
        inspectorController.view.frame = CGRect(x: 0, y: 0, width: 380, height: 700)
        inspectorController.view.setNeedsLayout()
        inspectorController.view.layoutIfNeeded()
        #expect(inspectorController.view.bounds.width == 380)
    }
}

extension DashboardTableEditorAndUITests {
    private static func makeSampleTableData() -> (DashboardAbsoluteWindow, DashboardWidgetData) {
        let now = Date(timeIntervalSince1970: 1_770_000_000)
        let window = DashboardAbsoluteWindow(from: now.addingTimeInterval(-3600), to: now)
        let request = CanonicalMetricRequest(
            project: "checkout-api",
            name: "http.requests",
            window: window,
            step: 60,
            aggregations: [.rate],
            whereFilters: [],
            groupBy: ["region", "service"],
            top: nil
        )
        let columnExecution = DashboardTableColumnExecution(
            id: "rps",
            label: "RPS",
            requestKey: .metric(request),
            effectiveAggregation: .rate,
            unit: "req/s",
            sparkline: true
        )
        let tablePlan = DashboardTableExecutionPlan(
            groupDimensions: ["service", "region"],
            columns: [columnExecution],
            defaultSortColumnID: "rps",
            defaultSortDirection: .desc,
            rowLimit: 25
        )
        let result = makeSampleRPSResult(now: now, window: window)
        let data = DashboardWidgetData.metricTable(
            plan: tablePlan,
            columns: [DashboardTableColumnData(column: columnExecution, payload: .metric(result))]
        )
        return (window, data)
    }

    private static func makeSampleRPSResult(now: Date, window: DashboardAbsoluteWindow) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.requests",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.requests",
                    type: .counter,
                    labels: ["service": "checkout", "region": "us-east"],
                    points: [
                        MetricPoint(timestamp: now.addingTimeInterval(-60), values: ["rate": 24], count: 1),
                        MetricPoint(timestamp: now, values: ["rate": 32], count: 1),
                    ],
                    summary: ["rate": 32]
                )
            ]
        )
    }
}
