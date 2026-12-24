// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Geo Map Query Planning, Editor & YAML Round-Trip")
@MainActor
struct DashboardGeoMapPlannerAndEditorTests {
    private static let now = Date(timeIntervalSince1970: 1_712_003_600)

    @Test("Planner compiles metric and formula geo_map widgets with wire top: nil and scalar formula output")
    func plannerCompilesValidMetricAndFormulaGeoMaps() throws {
        let document = makeValidPlanningDocument()
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.now)

        let inlinePos = DashboardWidgetPosition(sectionID: "geo", rowIndex: 0, widgetIndex: 0)
        guard case .executable(let inlineExec) = plan.widgetPlan(at: inlinePos)?.state,
            case .metric(let inlineReq) = inlineExec.primaryRequest
        else {
            Issue.record("Expected executable metric plan for inline geo_map")
            return
        }
        #expect(inlineReq.groupBy == ["country"] && inlineReq.top == nil && inlineReq.aggregations == [.p95])

        let namedPos = DashboardWidgetPosition(sectionID: "geo", rowIndex: 0, widgetIndex: 1)
        guard case .executable(let namedExec) = plan.widgetPlan(at: namedPos)?.state,
            case .metric(let namedReq) = namedExec.primaryRequest
        else {
            Issue.record("Expected executable metric plan for named query geo_map")
            return
        }
        #expect(namedReq.groupBy == ["state_code"] && namedReq.top == nil)

        let formulaPos = DashboardWidgetPosition(sectionID: "geo", rowIndex: 1, widgetIndex: 0)
        guard case .executable(let formulaExec) = plan.widgetPlan(at: formulaPos)?.state,
            case .metricBatch(let batchReq) = formulaExec.primaryRequest
        else {
            Issue.record("Expected executable batch plan for formula geo_map")
            return
        }
        #expect(batchReq.formulas.count == 1 && batchReq.formulas[0].output == .scalar)
        #expect(batchReq.formulas[0].top == nil)
    }

    @Test("Planner rejects log sources, multi/missing group_by, mismatched region_dimension, named top, and conflicts")
    func plannerRejectsInvalidGeoMapConfigurations() {
        let queries: [String: DashboardNamedQuery] = [
            "log_q": DashboardNamedQuery(source: .logs, groupBy: ["country"]),
            "metric_q": DashboardNamedQuery(metric: "http.requests", groupBy: ["country"]),
            "ungrouped_q": DashboardNamedQuery(metric: "http.requests", groupBy: []),
            "top_q": DashboardNamedQuery(metric: "http.requests", groupBy: ["country"], top: 5),
        ]

        for widget in makeInvalidGeoMapWidgets() {
            let doc = DashboardDocument(
                dashboard: "geo-invalid",
                title: "Geo Invalid",
                project: "edge",
                range: "1h",
                queries: queries,
                sections: [
                    DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .tall, widgets: [widget])])
                ]
            )
            let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
            guard case .failed = plan.widgetPlan(at: widget.position)?.state else {
                Issue.record("Expected planning failure for widget \(widget)")
                continue
            }
        }
    }

    @Test("Inspector mutations, type-switch cleanup, local validation, and YAML round-trip preserve geo_map options")
    func editorMutationsTypeSwitchAndYAMLRoundTrip() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "geo-edit", title: "Geo Edit")
        let widgetID = try session.tapAddPaletteWidget(.geoMap)

        var widget = try #require(session.widget(id: widgetID))
        #expect(widget.mapScope == .world)
        #expect(DashboardWidgetConfigurationReadiness.evaluate(widget).needsConfiguration)

        try configureValidUSStatesGeoMap(in: session, widgetID: widgetID)
        widget = try #require(session.widget(id: widgetID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(widget) == .ready)
        #expect(validate(widget, in: session).isEmpty)

        try session.updateWidget(id: widgetID) { $0.setRegionDimension("country") }
        #expect(
            validate(try #require(session.widget(id: widgetID)), in: session).contains {
                $0.field == "region_dimension"
            })

        try session.updateWidget(id: widgetID) { $0.setRegionDimension("state_code") }
        let compiled = try session.compile()
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(emittedYAML.contains("type: geo_map") && emittedYAML.contains("map_scope: us_states"))
        #expect(emittedYAML.contains("region_dimension: state_code"))
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == compiled.canonicalJSON)

        let switchPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .bar))
        #expect(switchPlan.knownFieldsToRemove.contains(.mapScope))
        #expect(switchPlan.knownFieldsToRemove.contains(.regionDimension))
        try session.switchWidgetType(id: widgetID, to: .bar)
        let switched = try #require(session.widget(id: widgetID))
        #expect(switched.kind == .known(.bar) && switched.mapScope == nil && switched.regionDimension == nil)
    }

    @Test("Bundled geo_map.yaml fixture parses to exact geo_map.golden.json and re-emits identically")
    func fixtureYAMLMatchesGoldenJSON() throws {
        let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "geo_map")
        let goldenJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "geo_map")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSON)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("geo_map golden JSON must be an object")
            return
        }
        let expectedJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        let parsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        #expect(parsedJSON == expectedJSON)

        let reemittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: parsedJSON)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(reemittedYAML) == expectedJSON)
    }

    @Test("Inspector local validation rejects geo_map formula mixing grouped and ungrouped leaf queries")
    func inspectorRejectsFormulaWithUngroupedLeafQuery() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "geo-formula-check", title: "Geo Formula")
        try session.addNamedQuery(name: "errors") { mutation in
            mutation.setMetric("http.errors")
            mutation.setGroupBy(["country"])
            mutation.setAggregation(.sum)
        }
        try session.addNamedQuery(name: "requests") { mutation in
            mutation.setMetric("http.requests")
            mutation.setAggregation(.sum)
        }
        let widgetID = try session.tapAddPaletteWidget(.geoMap)
        try session.updateWidget(id: widgetID) { $0.setFormula("errors / requests") }
        let widget = try #require(session.widget(id: widgetID))
        let diagnostics = validate(widget, in: session)
        #expect(diagnostics.contains { $0.field == "formula" && $0.message.contains("requests") })
    }

    private func configureValidUSStatesGeoMap(in session: DashboardEditSession, widgetID: UUID) throws {
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMetric("http.server.duration")
            mutation.setGroupBy(["state_code"])
            mutation.setAggregation(.p95)
            mutation.setMapScope(.usStates)
            mutation.setRegionDimension("state_code")
            mutation.setUnit("ms")
            try mutation.setTop(10)
            try mutation.setColourBy(
                DashboardColourThresholdsDraft(
                    warnAbove: 200,
                    criticalAbove: 500,
                    rawObject: ["warn_above": .double(200), "critical_above": .double(500)]
                )
            )
        }
    }

    private func validate(
        _ widget: DashboardWidgetDraft,
        in session: DashboardEditSession
    ) -> [DashboardInspectorDiagnostic] {
        DashboardWidgetDescriptorMatrix.validateWidget(
            widget, in: session.draft, referenceIndex: session.makeReferenceIndex()
        )
    }

    private func makeValidPlanningDocument() -> DashboardDocument {
        let queries: [String: DashboardNamedQuery] = [
            "us_reqs": DashboardNamedQuery(metric: "http.requests", groupBy: ["state_code"], aggregation: .rate),
            "eu_errs": DashboardNamedQuery(metric: "http.errors", groupBy: ["country"], aggregation: .sum),
            "eu_reqs": DashboardNamedQuery(metric: "http.requests", groupBy: ["country"], aggregation: .sum),
        ]
        let inlineWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "geo", rowIndex: 0, widgetIndex: 0),
            kind: .known(.geoMap), title: "World", metric: "http.duration", groupBy: ["country"],
            top: 5, aggregation: .p95, mapScope: .world, regionDimension: "country"
        )
        let namedWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "geo", rowIndex: 0, widgetIndex: 1),
            kind: .known(.geoMap), title: "US", query: "us_reqs", top: 10,
            mapScope: .usStates, regionDimension: "state_code"
        )
        let formulaWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "geo", rowIndex: 1, widgetIndex: 0),
            kind: .known(.geoMap), title: "EU Errors", formula: "(eu_errs / eu_reqs) * 100",
            top: 6, mapScope: .europe, regionDimension: "country"
        )
        return DashboardDocument(
            dashboard: "geo-plan", title: "Geo Plan", project: "edge", range: "1h", queries: queries,
            sections: [
                DashboardSection(
                    id: "geo", title: "Geo",
                    rows: [
                        DashboardRow(height: .tall, widgets: [inlineWidget, namedWidget]),
                        DashboardRow(height: .tall, widgets: [formulaWidget]),
                    ]
                )
            ]
        )
    }

    private func makeInvalidGeoMapWidgets() -> [DashboardWidget] {
        let pos = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        return [
            DashboardWidget(position: pos, kind: .known(.geoMap), source: .logs, groupBy: ["country"]),
            DashboardWidget(position: pos, kind: .known(.geoMap), query: "log_q"),
            DashboardWidget(position: pos, kind: .known(.geoMap), formula: "metric_q / log_q"),
            DashboardWidget(position: pos, kind: .known(.geoMap), formula: "metric_q / ungrouped_q"),
            DashboardWidget(position: pos, kind: .known(.geoMap), metric: "http.requests"),
            DashboardWidget(
                position: pos, kind: .known(.geoMap), metric: "http.requests", groupBy: ["country", "svc"]),
            DashboardWidget(
                position: pos, kind: .known(.geoMap), metric: "http.requests", groupBy: ["country"],
                regionDimension: "state"
            ),
            DashboardWidget(position: pos, kind: .known(.geoMap), query: "top_q"),
            DashboardWidget(
                position: pos, kind: .known(.geoMap), metric: "http.requests", groupBy: ["country"],
                threshold: DashboardThresholdRule(op: .greaterThan, value: 100)
            ),
            DashboardWidget(
                position: pos, kind: .known(.bar), metric: "http.requests", groupBy: ["country"], mapScope: .europe
            ),
        ]
    }
}
