// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Pie Planner, Editor, Transitions & YAML Round-Trip")
@MainActor
struct DashboardPiePlannerAndEditorTests {
    private static func makePlannerDocument(rows: [DashboardRow]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "pie-plan",
            title: "Pie Plan",
            project: "checkout-api",
            queries: [
                "http_sum": DashboardNamedQuery(metric: "http.requests", groupBy: ["status_class"], aggregation: .sum),
                "http_top": DashboardNamedQuery(
                    metric: "http.requests",
                    groupBy: ["status_class"],
                    top: 3,
                    aggregation: .sum
                ),
                "http_p99": DashboardNamedQuery(metric: "http.latency", groupBy: ["service"], aggregation: .p99),
                "err_logs": DashboardNamedQuery(source: .logs, levels: [.error]),
            ],
            sections: [DashboardSection(id: "s", title: "Section", rows: rows)]
        )
    }

    private static func makeSessionWithPieQueries() throws -> DashboardEditSession {
        let session = try DashboardEditSession.makeNewBoard(name: "pie-editor", title: "Pie Editor")
        _ = try session.addNamedQuery(name: "http_sum") { query in
            query.setMetric("http.requests")
            query.setGroupBy(["status_class"])
            query.setAggregation(.sum)
        }
        _ = try session.addNamedQuery(name: "http_top") { query in
            query.setMetric("http.requests")
            query.setGroupBy(["status_class"])
            query.setAggregation(.sum)
            try query.setTop(3)
        }
        return session
    }

    @Test("DashboardQueryPlanner emits wire top == nil for metric and formula pie widgets and deduplicates requests")
    func plannerEmitsCompleteDenominatorAndDeduplicates() throws {
        let pieA = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.pie),
            query: "http_sum",
            top: 2,
            pieStyle: .donut,
            showTotal: true,
            pieLabels: .percent
        )
        let pieB = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
            kind: .known(.pie),
            query: "http_sum",
            top: 4
        )
        let formulaPie = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 1, widgetIndex: 0),
            kind: .known(.pie),
            formula: "http_sum * 2",
            top: 2
        )

        let document = Self.makePlannerDocument(rows: [
            DashboardRow(height: .medium, widgets: [pieA, pieB]),
            DashboardRow(height: .medium, widgets: [formulaPie]),
        ])
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        guard case .executable(let execA) = try #require(plan.widgetPlan(at: pieA.position)).state,
            case .metric(let reqA) = execA.primaryRequest,
            case .executable(let execB) = try #require(plan.widgetPlan(at: pieB.position)).state,
            case .metric(let reqB) = execB.primaryRequest
        else {
            Issue.record("Expected executable metric requests for pieA and pieB")
            return
        }
        #expect(reqA.top == nil && reqB.top == nil && reqA == reqB)
        #expect(plan.dependentsByRequest[.metric(reqA)]?.count == 2)

        guard case .executable(let execFormula) = try #require(plan.widgetPlan(at: formulaPie.position)).state,
            case .metricBatch(let batch) = execFormula.primaryRequest,
            let target = execFormula.formulaTarget
        else {
            Issue.record("Expected executable batch plan for formulaPie")
            return
        }
        #expect(batch.formulas.first?.output == .scalar && batch.formulas.first?.top == nil && target.top == 2)
    }

    @Test("DashboardQueryPlanner rejects non-additive aggs, named query top, and invalid pie options")
    func plannerRejectsInvalidPieConfigurations() throws {
        let invalidWidgets: [DashboardWidget] = [
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
                kind: .known(.pie),
                query: "http_top"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
                kind: .known(.pie),
                query: "http_p99"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 1, widgetIndex: 0),
                kind: .known(.pie),
                query: "http_sum",
                pieStyle: .pie,
                showTotal: true
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 1, widgetIndex: 1),
                kind: .known(.bar),
                query: "http_sum",
                pieStyle: .donut
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 2, widgetIndex: 0),
                kind: .known(.pie),
                formula: "http_p99 * 2"
            ),
        ]
        let document = Self.makePlannerDocument(rows: [
            DashboardRow(height: .medium, widgets: [invalidWidgets[0], invalidWidgets[1]]),
            DashboardRow(height: .medium, widgets: [invalidWidgets[2], invalidWidgets[3]]),
            DashboardRow(height: .medium, widgets: [invalidWidgets[4]]),
        ])
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        for widget in invalidWidgets {
            let compiled = try #require(plan.widgetPlan(at: widget.position))
            if case .failed = compiled.state {
                // Expected fail-closed planning error.
            } else {
                Issue.record("Expected .failed planning state at \(widget.position), got \(compiled.state)")
            }
        }
    }

    @Test("DashboardQueryPlanner rejects non-additive aggregation on log-backed pie widgets")
    func plannerRejectsNonAdditiveAggregationOnLogBackedPie() throws {
        let inlineLogPie = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.pie),
            source: .logs,
            groupBy: ["service"],
            aggregation: .p95
        )
        let namedLogPie = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
            kind: .known(.pie),
            query: "err_logs",
            groupBy: ["service"],
            aggregation: .avg
        )
        let document = Self.makePlannerDocument(rows: [
            DashboardRow(height: .medium, widgets: [inlineLogPie, namedLogPie])
        ])
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        for widget in [inlineLogPie, namedLogPie] {
            let compiled = try #require(plan.widgetPlan(at: widget.position))
            if case .failed(.invalidAggregation) = compiled.state {
                // Expected additive aggregation rejection before log dispatch.
            } else {
                Issue.record("Expected .failed(.invalidAggregation) at \(widget.position), got \(compiled.state)")
            }
        }
    }

    @Test("Pie YAML fixture round-trips deterministically through canonical JSON and YAML emission")
    func pieYAMLFixtureRoundTrip() throws {
        let pieYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "pie_donut")
        let goldenJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "pie_donut")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSON)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("pie_donut golden JSON must be an object")
            return
        }
        let expectedCanonical = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(pieYAML) == expectedCanonical)

        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonical)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == expectedCanonical)
        #expect(emittedYAML.contains("pie_style: donut"))
        #expect(emittedYAML.contains("show_total: true"))
        #expect(emittedYAML.contains("pie_labels: percent"))
    }

    @Test("Editor seed sets agg: .sum and inspector mutations validate cleanly against Go rules")
    func editorSeedMutationsAndValidation() throws {
        let session = try Self.makeSessionWithPieQueries()
        let pieID = try session.tapAddPaletteWidget(.pie)
        #expect(try #require(session.widget(id: pieID)).aggregation == .sum)

        try session.updateWidget(id: pieID) { widget in
            widget.setQuery("http_sum")
            widget.setPieStyle(.donut)
            widget.setShowTotal(true)
            widget.setPieLabels(.both)
            try widget.setTop(2)
        }
        let refIndex = DashboardInspectorReferenceIndex(draft: session.draft)
        let validWidget = try #require(session.widget(id: pieID))
        #expect(
            DashboardWidgetDescriptorMatrix.validateWidget(
                validWidget,
                in: session.draft,
                referenceIndex: refIndex
            ).isEmpty
        )

        try session.updateWidget(id: pieID) { widget in
            widget.setPieStyle(.pie)
            widget.setQuery("http_top")
            widget.setAggregation(.p95)
        }
        let invalidWidget = try #require(session.widget(id: pieID))
        let fields = Set(
            DashboardWidgetDescriptorMatrix.validateWidget(
                invalidWidget,
                in: session.draft,
                referenceIndex: refIndex
            ).map(\.field)
        )
        #expect(fields.isSuperset(of: ["show_total", "query", "agg"]))
    }

    @Test("Type switching pie <-> bar drops pie-only and bar-only fields cleanly")
    func pieToBarAndBackTypeSwitchCleanup() throws {
        let session = try Self.makeSessionWithPieQueries()
        let pieID = try session.tapAddPaletteWidget(.pie)
        try session.updateWidget(id: pieID) { widget in
            widget.setQuery("http_sum")
            widget.setPieStyle(.donut)
            widget.setShowTotal(true)
            widget.setPieLabels(.value)
        }

        let toBarPlan = try #require(session.planWidgetTypeSwitch(widgetID: pieID, to: .bar))
        #expect(Set(toBarPlan.knownFieldsToRemove).isSuperset(of: [.pieStyle, .showTotal, .pieLabels]))

        try session.switchWidgetType(id: pieID, to: .bar)
        let switchedToBar = try #require(session.widget(id: pieID))
        #expect(switchedToBar.pieStyle == nil && !switchedToBar.showTotal && switchedToBar.pieLabels == nil)
        #expect(switchedToBar.rawObject["pie_style"] == nil && switchedToBar.rawObject["show_total"] == nil)
        #expect(switchedToBar.rawObject["pie_labels"] == nil)

        try session.updateWidget(id: pieID) { try $0.setColourBy(DashboardColourThresholdsDraft(warnAbove: 50)) }
        let backToPie = try #require(session.planWidgetTypeSwitch(widgetID: pieID, to: .pie))
        #expect(backToPie.knownFieldsToRemove.contains(.colourBy))

        try session.switchWidgetType(id: pieID, to: .pie)
        #expect(try #require(session.widget(id: pieID)).colourBy == nil)
    }
}
