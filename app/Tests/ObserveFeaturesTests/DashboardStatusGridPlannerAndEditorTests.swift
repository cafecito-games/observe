// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Status Grid Query Planning, Editor Validation & YAML Round-Trip")
struct DashboardStatusGridPlannerAndEditorTests {
    private let now = Date(timeIntervalSince1970: 1_750_000_000)

    private var defaultThresholds: DashboardColourThresholds {
        DashboardColourThresholds(warnAbove: 80, criticalAbove: 95)
    }

    private func makeBoard(
        range: String = "1h",
        widget: DashboardWidget,
        queries: [String: DashboardNamedQuery] = [:]
    ) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "fleet-health",
            title: "Fleet health",
            project: "prod-api",
            range: range,
            queries: queries,
            sections: [
                DashboardSection(
                    id: "fleet",
                    title: "Fleet",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    private func compileSingleWidget(
        _ widget: DashboardWidget,
        range: String = "1h",
        queries: [String: DashboardNamedQuery] = [:]
    ) throws -> DashboardWidgetPlanState {
        let document = makeBoard(range: range, widget: widget, queries: queries)
        let plan = DashboardQueryPlanner.compile(document: document, viewerState: DashboardViewerState(), now: now)
        return try #require(plan.widgetPlan(at: widget.position)).state
    }

    @Test("Plans metric status_grid with default agg .last, top nil on wire, and auto-step clamped <= freshness")
    func plansMetricStatusGridDefaultsAndAutoStepClamp() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0),
            kind: .known(.statusGrid),
            metric: "host.cpu.utilization",
            groupBy: ["server_id"],
            top: 4,
            colourBy: defaultThresholds,
            freshness: "2m"
        )
        let state = try compileSingleWidget(widget, range: "24h")
        guard case .executable(let execution) = state,
            case .metric(let request) = execution.primaryRequest
        else {
            Issue.record("Expected executable metric plan, got \(state)")
            return
        }
        #expect(request.aggregations == [MetricAggregation.last])
        #expect(request.top == nil)
        #expect(request.groupBy == ["server_id"])
        #expect(request.step <= 120)
        #expect(request.step >= TimeRange.minimumStep)
    }

    @Test("Plans formula status_grid with .series output and top nil on wire")
    func plansFormulaStatusGridWithSeriesOutput() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0),
            kind: .known(.statusGrid),
            formula: "errors / total * 100",
            top: 3,
            colourBy: defaultThresholds,
            freshness: "2m"
        )
        let queries: [String: DashboardNamedQuery] = [
            "errors": DashboardNamedQuery(metric: "http.errors", groupBy: ["server_id"], aggregation: .sum),
            "total": DashboardNamedQuery(metric: "http.requests", groupBy: ["server_id"], aggregation: .sum),
        ]
        let state = try compileSingleWidget(widget, range: "24h", queries: queries)
        guard case .executable(let execution) = state,
            case .metricBatch(let batch) = execution.primaryRequest
        else {
            Issue.record("Expected executable batch plan, got \(state)")
            return
        }
        #expect(batch.formulas.last?.output == .series)
        #expect(batch.formulas.last?.top == nil)
        #expect(batch.step <= 120)
        #expect(batch.queries.allSatisfy { $0.aggregation == .sum })
    }

    @Test("Formula status_grid defaults omitted metric leaf aggregation to .last while honoring explicit overrides")
    func plansFormulaStatusGridLeafAggregationDefaultsAndOverrides() throws {
        let position = DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0)
        let omittedAggQueries: [String: DashboardNamedQuery] = [
            "used": DashboardNamedQuery(metric: "host.memory.used", groupBy: ["server_id"]),
            "total": DashboardNamedQuery(metric: "host.memory.total", groupBy: ["server_id"]),
        ]
        let defaultWidget = DashboardWidget(
            position: position,
            kind: .known(.statusGrid),
            formula: "used / total * 100",
            colourBy: defaultThresholds
        )
        let defaultState = try compileSingleWidget(defaultWidget, range: "1h", queries: omittedAggQueries)
        guard case .executable(let defaultExecution) = defaultState,
            case .metricBatch(let defaultBatch) = defaultExecution.primaryRequest
        else {
            Issue.record("Expected executable batch plan, got \(defaultState)")
            return
        }
        #expect(defaultBatch.queries.count == 2)
        for leaf in defaultBatch.queries {
            #expect(leaf.aggregation == .last)
        }

        let mixedQueries: [String: DashboardNamedQuery] = [
            "used": DashboardNamedQuery(metric: "host.memory.used", groupBy: ["server_id"]),
            "total": DashboardNamedQuery(metric: "host.memory.total", groupBy: ["server_id"], aggregation: .sum),
        ]
        let widgetOverride = DashboardWidget(
            position: position,
            kind: .known(.statusGrid),
            formula: "used / total * 100",
            aggregation: .max,
            colourBy: defaultThresholds
        )
        let overrideState = try compileSingleWidget(widgetOverride, range: "1h", queries: mixedQueries)
        guard case .executable(let overrideExecution) = overrideState,
            case .metricBatch(let overrideBatch) = overrideExecution.primaryRequest
        else {
            Issue.record("Expected executable batch plan, got \(overrideState)")
            return
        }
        let aggregationsByName = Dictionary(
            uniqueKeysWithValues: overrideBatch.queries.map { ($0.name, $0.aggregation) })
        #expect(aggregationsByName["used"] == .max)
        #expect(aggregationsByName["total"] == .sum)
    }

    @Test("Planner rejects invalid freshness, missing group_by/colour_by, logs, and named query top")
    func plannerRejectsInvalidStatusGridOptions() throws {
        let position = DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0)
        let queries: [String: DashboardNamedQuery] = [
            "host_cpu_top": DashboardNamedQuery(
                metric: "host.cpu.utilization", groupBy: ["server_id"], top: 5, aggregation: .last
            ),
            "app_logs": DashboardNamedQuery(source: .logs),
            "ungrouped": DashboardNamedQuery(metric: "http.requests", aggregation: .sum),
        ]

        let invalidFreshness = ["5s", "2h", "bogus"].map { value in
            DashboardWidget(
                position: position, kind: .known(.statusGrid), metric: "host.cpu", groupBy: ["server_id"],
                colourBy: defaultThresholds, freshness: value
            )
        }
        let invalidConfigs: [DashboardWidget] = [
            DashboardWidget(
                position: position, kind: .known(.statusGrid), metric: "host.cpu", groupBy: ["server_id"],
                step: "5m", colourBy: defaultThresholds, freshness: "2m"
            ),
            DashboardWidget(
                position: position, kind: .known(.statusGrid), metric: "host.cpu", colourBy: defaultThresholds
            ),
            DashboardWidget(position: position, kind: .known(.statusGrid), metric: "host.cpu", groupBy: ["server_id"]),
            DashboardWidget(
                position: position, kind: .known(.statusGrid), source: .logs, groupBy: ["server_id"],
                colourBy: defaultThresholds
            ),
            DashboardWidget(
                position: position, kind: .known(.statusGrid), query: "app_logs", groupBy: ["server_id"],
                colourBy: defaultThresholds
            ),
            DashboardWidget(
                position: position, kind: .known(.statusGrid), query: "host_cpu_top", colourBy: defaultThresholds
            ),
            DashboardWidget(
                position: position, kind: .known(.statusGrid), formula: "ungrouped * 2", colourBy: defaultThresholds
            ),
        ]

        for widget in invalidFreshness + invalidConfigs {
            let state = try compileSingleWidget(widget, range: "1h", queries: queries)
            guard case .failed = state else {
                Issue.record("Expected planning failure for widget \(widget)")
                continue
            }
        }
    }

    @Test("Planner rejects status_grid options on stat and service_graph widgets")
    func plannerRejectsStatusGridOptionsOnOtherWidgets() throws {
        let position = DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0)
        let invalidWidgets: [DashboardWidget] = [
            DashboardWidget(position: position, kind: .known(.stat), metric: "host.cpu", freshness: "5m"),
            DashboardWidget(position: position, kind: .known(.stat), metric: "host.cpu", statusSort: .name),
            DashboardWidget(position: position, kind: .known(.stat), metric: "host.cpu", tileValues: true),
            DashboardWidget(position: position, kind: .known(.serviceGraph), project: "prod-api", freshness: "5m"),
            DashboardWidget(
                position: position, kind: .known(.serviceGraph), project: "prod-api", statusSort: .severity
            ),
            DashboardWidget(position: position, kind: .known(.serviceGraph), project: "prod-api", tileValues: true),
            DashboardWidget(
                position: position,
                kind: .known(.diagram),
                freshness: "5m",
                mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n"
            ),
            DashboardWidget(
                position: position,
                kind: .known(.diagram),
                statusSort: .severity,
                mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n"
            ),
            DashboardWidget(
                position: position,
                kind: .known(.diagram),
                tileValues: true,
                mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n"
            ),
        ]
        for widget in invalidWidgets {
            let state = try compileSingleWidget(widget, range: "1h")
            guard case .failed = state else {
                Issue.record("Expected planning failure for widget \(widget)")
                continue
            }
        }
    }
}

extension DashboardStatusGridPlannerAndEditorTests {
    @Test("Status grid YAML fixture round-trips deterministically through canonical JSON and YAML emission")
    func statusGridYAMLFixtureRoundTrip() throws {
        let statusGridYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "status_grid")
        let goldenJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "status_grid")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSON)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("status_grid golden JSON must be an object")
            return
        }
        let expectedCanonical = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(statusGridYAML) == expectedCanonical)

        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonical)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == expectedCanonical)
        #expect(emittedYAML.contains("freshness: 5m"))
        #expect(emittedYAML.contains("status_sort: name"))
        #expect(emittedYAML.contains("tile_values: true"))
    }

    @Test("Editor seed, local validation, and type-switch cleanup preserve status_grid options")
    @MainActor
    func editorSeedValidationAndTypeSwitchCleanup() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "fleet-edit", title: "Fleet Edit")
        let widgetID = try session.tapAddPaletteWidget(.statusGrid)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMetric("host.cpu.utilization")
            mutation.setGroupBy(["server_id"])
            mutation.setFreshness("2m")
            mutation.setStatusSort(.severity)
            mutation.setTileValues(true)
            try mutation.setTop(12)
        }
        let configured = try #require(session.widget(id: widgetID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(configured) == .ready)

        let localDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            configured,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(localDiagnostics.isEmpty)

        // Setting freshness shorter than 10s produces local inspector diagnostic on "freshness".
        try session.updateWidget(id: widgetID) { $0.setFreshness("5s") }
        let badWidget = try #require(session.widget(id: widgetID))
        let badDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            badWidget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(badDiagnostics.contains { $0.field == "freshness" })

        // Restore valid freshness and verify type switch cleans up status_grid-only fields.
        try session.updateWidget(id: widgetID) { $0.setFreshness("2m") }
        let switchPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .stat))
        #expect(switchPlan.knownFieldsToRemove.contains(.freshness))
        #expect(switchPlan.knownFieldsToRemove.contains(.statusSort))
        #expect(switchPlan.knownFieldsToRemove.contains(.tileValues))

        try session.switchWidgetType(id: widgetID, to: .stat)
        let switched = try #require(session.widget(id: widgetID))
        #expect(switched.kind == .known(.stat))
        #expect(switched.freshness == nil)
        #expect(switched.statusSort == nil)
        #expect(!switched.tileValues)
    }
}
