// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Treemap Planner, Editor, Transitions & YAML Round-Trip")
@MainActor
struct DashboardTreemapPlannerAndEditorTests {
    private static func makePlannerDocument(rows: [DashboardRow]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "treemap-plan",
            title: "Treemap Plan",
            project: "infra",
            queries: [
                "disk_used": DashboardNamedQuery(
                    metric: "host.disk.used_bytes",
                    groupBy: ["host", "directory"],
                    aggregation: .sum
                ),
                "disk_cached": DashboardNamedQuery(
                    metric: "host.disk.cached_bytes",
                    groupBy: ["host", "directory"],
                    aggregation: .sum
                ),
                "disk_reversed": DashboardNamedQuery(
                    metric: "host.disk.cached_bytes",
                    groupBy: ["directory", "host"],
                    aggregation: .sum
                ),
                "disk_ungrouped": DashboardNamedQuery(metric: "host.disk.used_bytes", aggregation: .sum),
                "disk_top": DashboardNamedQuery(
                    metric: "host.disk.used_bytes",
                    groupBy: ["host", "directory"],
                    top: 5,
                    aggregation: .sum
                ),
                "disk_p95": DashboardNamedQuery(
                    metric: "host.disk.used_bytes",
                    groupBy: ["host", "directory"],
                    aggregation: .p95
                ),
            ],
            sections: [DashboardSection(id: "s", title: "Storage", rows: rows)]
        )
    }

    private static func makeInvalidPlannerWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
                kind: .known(.treemap),
                query: "disk_ungrouped"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
                kind: .known(.treemap),
                query: "disk_top"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 1, widgetIndex: 0),
                kind: .known(.treemap),
                query: "disk_p95"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 1, widgetIndex: 1),
                kind: .known(.treemap),
                formula: "disk_used + disk_reversed"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 2, widgetIndex: 0),
                kind: .known(.treemap),
                source: .logs
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 2, widgetIndex: 1),
                kind: .known(.serviceGraph),
                project: "infra",
                treemapLabels: .both
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 3, widgetIndex: 0),
                kind: .known(.bar),
                query: "disk_used",
                treemapColour: .leaf
            ),
        ]
    }

    @Test("DashboardQueryPlanner emits wire top == nil, deduplicates sorted groupBy, and preserves authored order")
    func plannerEmitsCompleteHierarchyAndDeduplicates() throws {
        let treemapHostDir = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.treemap),
            metric: "host.disk.used_bytes",
            groupBy: ["host", "directory"],
            top: 5,
            aggregation: .sum,
            treemapLabels: .both,
            treemapColour: .parent
        )
        let treemapDirHost = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
            kind: .known(.treemap),
            metric: "host.disk.used_bytes",
            groupBy: ["directory", "host"],
            top: 3,
            aggregation: .sum
        )
        let document = Self.makePlannerDocument(rows: [
            DashboardRow(height: .tall, widgets: [treemapHostDir, treemapDirHost])
        ])
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        guard case .executable(let execA) = try #require(plan.widgetPlan(at: treemapHostDir.position)).state,
            case .metric(let reqA) = execA.primaryRequest,
            case .executable(let execB) = try #require(plan.widgetPlan(at: treemapDirHost.position)).state,
            case .metric(let reqB) = execB.primaryRequest
        else {
            Issue.record("Expected executable metric requests for both treemap widgets")
            return
        }
        #expect(reqA.top == nil && reqB.top == nil && reqA == reqB)
        #expect(reqA.groupBy == ["directory", "host"])
        #expect(plan.dependentsByRequest[.metric(reqA)]?.count == 2)
        let configA = MetricWidgetResolvedConfig.resolve(widget: treemapHostDir, document: document)
        let configB = MetricWidgetResolvedConfig.resolve(widget: treemapDirHost, document: document)
        #expect(configA.groupBy == ["host", "directory"] && configB.groupBy == ["directory", "host"])
    }

    @Test("DashboardQueryPlanner compiles formula treemap as scalar batch with wire top == nil")
    func plannerCompilesFormulaTreemapWithScalarOutputAndNilWireTop() throws {
        let formulaTreemap = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.treemap),
            formula: "disk_used + disk_cached",
            top: 4
        )
        let document = Self.makePlannerDocument(rows: [DashboardRow(height: .tall, widgets: [formulaTreemap])])
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        guard case .executable(let execFormula) = try #require(plan.widgetPlan(at: formulaTreemap.position)).state,
            case .metricBatch(let batch) = execFormula.primaryRequest,
            let target = execFormula.formulaTarget
        else {
            Issue.record("Expected executable batch plan for formulaTreemap")
            return
        }
        #expect(batch.formulas.first?.output == .scalar && batch.formulas.first?.top == nil)
        #expect(target.top == 4 && target.groupedDimensions == ["host", "directory"])
    }

    @Test("DashboardQueryPlanner rejects invalid treemap configs and treemap options on non-treemap widgets")
    func plannerRejectsInvalidTreemapConfigurations() throws {
        let invalidWidgets = Self.makeInvalidPlannerWidgets()
        let rows = [
            DashboardRow(height: .tall, widgets: [invalidWidgets[0], invalidWidgets[1]]),
            DashboardRow(height: .tall, widgets: [invalidWidgets[2], invalidWidgets[3]]),
            DashboardRow(height: .tall, widgets: [invalidWidgets[4], invalidWidgets[5]]),
            DashboardRow(height: .tall, widgets: [invalidWidgets[6]]),
        ]
        let plan = DashboardQueryPlanner.compile(
            document: Self.makePlannerDocument(rows: rows),
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        for widget in invalidWidgets {
            let state = try #require(plan.widgetPlan(at: widget.position)).state
            if case .failed = state {
            } else {
                Issue.record("Expected planning failure for \(widget.position), got \(state)")
            }
        }
    }

    private static func makeSessionWithTreemapQueries() throws -> DashboardEditSession {
        let session = try DashboardEditSession.makeNewBoard(name: "disk-usage", title: "Disk Usage")
        _ = try session.addNamedQuery(name: "disk_used") { query in
            query.setMetric("host.disk.used_bytes")
            query.setGroupBy(["host", "directory"])
            query.setAggregation(.sum)
        }
        _ = try session.addNamedQuery(name: "disk_top") { query in
            query.setMetric("host.disk.used_bytes")
            query.setGroupBy(["host", "directory"])
            query.setAggregation(.sum)
            try query.setTop(5)
        }
        return session
    }
}

extension DashboardTreemapPlannerAndEditorTests {
    @Test("Treemap YAML fixture round-trips deterministically through canonical JSON and YAML emission")
    func treemapYAMLFixtureRoundTrip() throws {
        let treemapYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "treemap_disk_usage")
        let goldenJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "treemap_disk_usage")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSON)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("treemap_disk_usage golden JSON must be an object")
            return
        }
        let expectedCanonical = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(treemapYAML) == expectedCanonical)

        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonical)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == expectedCanonical)
        #expect(emittedYAML.contains("type: treemap"))
        #expect(emittedYAML.contains("treemap_labels: both"))
        #expect(emittedYAML.contains("treemap_colour: parent"))
    }

    @Test("Editor seed sets agg: .sum, reorders group_by, and validates against Go rules")
    func editorSeedReorderingAndValidation() throws {
        let session = try Self.makeSessionWithTreemapQueries()
        let widgetID = try session.tapAddPaletteWidget(.treemap)
        let seed = try #require(session.widget(id: widgetID))
        #expect(seed.aggregation == .sum)
        #expect(DashboardWidgetConfigurationReadiness.evaluate(seed).needsConfiguration)

        try session.updateWidget(id: widgetID) { widget in
            widget.setMetric("host.disk.used_bytes")
            widget.setGroupBy(["host", "directory"])
            try widget.setTop(5)
            widget.setTreemapLabels(.value)
            widget.setTreemapColour(.leaf)
            widget.setUnit("bytes")
        }
        try session.updateWidget(id: widgetID) { $0.setGroupBy(["directory", "host"]) }

        let validWidget = try #require(session.widget(id: widgetID))
        #expect(!DashboardWidgetConfigurationReadiness.evaluate(validWidget).needsConfiguration)
        #expect(validWidget.groupBy == ["directory", "host"])
        #expect(validWidget.treemapLabels == .value && validWidget.treemapColour == .leaf && validWidget.top == 5)

        let refIndex = DashboardInspectorReferenceIndex(draft: session.draft)
        #expect(
            DashboardWidgetDescriptorMatrix.validateWidget(
                validWidget,
                in: session.draft,
                referenceIndex: refIndex
            ).isEmpty
        )

        try session.updateWidget(id: widgetID) { widget in
            widget.setMetric(nil)
            widget.setQuery("disk_top")
            widget.setGroupBy([])
            widget.setAggregation(.p95)
        }
        let invalidWidget = try #require(session.widget(id: widgetID))
        let invalidFields = Set(
            DashboardWidgetDescriptorMatrix.validateWidget(
                invalidWidget,
                in: session.draft,
                referenceIndex: refIndex
            ).map(\.field)
        )
        #expect(invalidFields.isSuperset(of: ["query", "agg"]))
    }

    @Test("Type switching treemap <-> bar cleans up treemap-only and bar-only fields cleanly")
    func treemapToBarAndBackTypeSwitchCleanup() throws {
        let session = try Self.makeSessionWithTreemapQueries()
        let widgetID = try session.tapAddPaletteWidget(.treemap)
        try session.updateWidget(id: widgetID) { widget in
            widget.setQuery("disk_used")
            widget.setTreemapLabels(.percent)
            widget.setTreemapColour(.leaf)
            try widget.setTop(4)
        }

        let toBarPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .bar))
        #expect(Set(toBarPlan.knownFieldsToRemove).isSuperset(of: [.treemapLabels, .treemapColour]))

        try session.switchWidgetType(id: widgetID, to: .bar)
        let switchedToBar = try #require(session.widget(id: widgetID))
        #expect(switchedToBar.treemapLabels == nil && switchedToBar.treemapColour == nil)
        #expect(switchedToBar.rawObject["treemap_labels"] == nil && switchedToBar.rawObject["treemap_colour"] == nil)

        try session.updateWidget(id: widgetID) { try $0.setColourBy(DashboardColourThresholdsDraft(warnAbove: 50)) }
        let backToTreemap = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .treemap))
        #expect(backToTreemap.knownFieldsToRemove.contains(.colourBy))

        try session.switchWidgetType(id: widgetID, to: .treemap)
        #expect(try #require(session.widget(id: widgetID)).colourBy == nil)
    }

    @Test("Diagram widget rejects treemap_labels and treemap_colour in planner validation")
    func diagramWidgetRejectsTreemapOptions() {
        let labelsWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Bad diagram labels",
            treemapLabels: .both,
            mermaid: "flowchart LR\n  A --> B"
        )
        let colourWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.diagram),
            title: "Bad diagram colour",
            treemapColour: .leaf,
            mermaid: "flowchart LR\n  A --> B"
        )
        let document = Self.makePlannerDocument(
            rows: [DashboardRow(height: .medium, widgets: [labelsWidget, colourWidget])]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricNames: [],
            now: DashboardPlannerTestFixtures.referenceNow
        )

        #expect(plan.allWidgets.count == 2)
        for widgetPlan in plan.allWidgets {
            if case .failed(let error) = widgetPlan.state {
                #expect(String(describing: error).contains("treemap_"))
            } else {
                let stateDescription = String(describing: widgetPlan.state)
                Issue.record("Expected diagram widget with treemap option to fail planning, got \(stateDescription)")
            }
        }
    }
}
