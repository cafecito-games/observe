// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard State Timeline Planner & iPad Editor")
struct StateTimelinePlannerAndEditorTests {
    private static let validStateMap: [DashboardStateMapping] = [
        DashboardStateMapping(label: "Healthy", tone: .healthy, value: 1),
        DashboardStateMapping(label: "Down", tone: .critical, value: 0),
    ]

    @Test("Planner compiles metric and formula state_timeline widgets with last default aggregation")
    func plannerCompilesMetricAndFormulaTimelines() throws {
        let record = try ObserveContractFixtures.stateTimelineDashboardRecord()
        let plan = DashboardQueryPlanner.compile(
            document: record.document,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )

        #expect(plan.allWidgets.count == 2)
        guard case .executable(let exactExec) = plan.allWidgets[0].state,
            case .metric(let metricRequest) = exactExec.primaryRequest
        else {
            Issue.record("Expected executable metric request for first state_timeline widget")
            return
        }
        #expect(metricRequest.aggregations == [.last])

        guard case .executable(let formulaExec) = plan.allWidgets[1].state,
            case .metricBatch(let batchRequest) = formulaExec.primaryRequest
        else {
            Issue.record("Expected executable metricBatch request for formula state_timeline widget")
            return
        }
        #expect(batchRequest.formulas.last?.output == .series)
        #expect(formulaExec.formulaTarget?.effectiveAggregation == .last)
    }

    @Test("Formula state_timeline defaults omitted metric operand agg to last while preserving explicit operand agg")
    func formulaTimelineDefaultsOmittedOperandAggToLast() throws {
        let firstPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let secondPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)
        let queries: [String: DashboardNamedQuery] = [
            "probe": DashboardNamedQuery(source: .metrics, metric: "service.probe.status", groupBy: ["service"]),
            "explicit_min": DashboardNamedQuery(
                source: .metrics, metric: "service.probe.status", groupBy: ["service"], aggregation: .min
            ),
        ]
        let widgets = [
            DashboardWidget(
                position: firstPosition, kind: .known(.stateTimeline), formula: "probe * 1",
                stateMap: Self.validStateMap
            ),
            DashboardWidget(
                position: secondPosition, kind: .known(.stateTimeline), formula: "probe + explicit_min",
                stateMap: Self.validStateMap
            ),
        ]
        let document = DashboardDocument(
            version: 1, dashboard: "formula-agg", title: "Formula Agg", project: "checkout-api", queries: queries,
            sections: [
                DashboardSection(
                    id: "overview", title: "Overview", rows: [DashboardRow(height: .medium, widgets: widgets)])
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document, viewerState: DashboardViewerState(), now: DashboardPlannerTestFixtures.referenceNow
        )

        guard case .executable(let firstExec) = plan.allWidgets[0].state,
            case .metricBatch(let firstBatch) = firstExec.primaryRequest,
            case .executable(let secondExec) = plan.allWidgets[1].state,
            case .metricBatch(let secondBatch) = secondExec.primaryRequest
        else {
            Issue.record("Expected executable metricBatch plans for formula state_timeline widgets")
            return
        }
        #expect(firstBatch.queries.first { $0.name == "probe" }?.aggregation == .last)
        #expect(firstBatch.formulas.last?.aggregation == .last)
        #expect(firstExec.formulaTarget?.effectiveAggregation == .last)
        #expect(secondBatch.queries.first { $0.name == "probe" }?.aggregation == .last)
        #expect(secondBatch.queries.first { $0.name == "explicit_min" }?.aggregation == .min)
    }

    @Test("Planner defaults omitted agg to last and deduplicates identical state_timeline requests")
    func plannerDefaultsOmittedAggAndDeduplicates() {
        let firstPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let secondPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)
        let dedupDocument = DashboardDocument(
            version: 1,
            dashboard: "dedup-timeline",
            title: "Dedup Timeline",
            project: "checkout-api",
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: firstPosition, kind: .known(.stateTimeline),
                                    metric: "service.probe.status", groupBy: ["service"],
                                    stateMap: Self.validStateMap
                                ),
                                DashboardWidget(
                                    position: secondPosition, kind: .known(.stateTimeline),
                                    metric: "service.probe.status", groupBy: ["service"],
                                    stateMap: Self.validStateMap
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
        let dedupPlan = DashboardQueryPlanner.compile(
            document: dedupDocument,
            viewerState: DashboardViewerState(),
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(dedupPlan.requests.count == 1)
        if case .metric(let request) = dedupPlan.requests.first {
            #expect(request.aggregations == [.last])
        } else {
            Issue.record("Expected deduplicated metric request")
        }
    }

    @Test("Planner fails closed on logs source and invalid or overlapping state_map")
    func plannerRejectsLogsAndInvalidStateMaps() {
        for testCase in Self.makeInvalidStateTimelineWidgets() {
            let document = DashboardDocument(
                version: 1, dashboard: "invalid-timeline", title: "Invalid", project: "checkout-api",
                sections: [
                    DashboardSection(
                        id: "overview", title: "Overview",
                        rows: [DashboardRow(height: .medium, widgets: [testCase.widget])]
                    )
                ]
            )
            let plan = DashboardQueryPlanner.compile(
                document: document, viewerState: DashboardViewerState(),
                now: DashboardPlannerTestFixtures.referenceNow
            )
            if case .failed = plan.allWidgets.first?.state {
                // Expected fail-closed planning error.
            } else {
                let actual = String(describing: plan.allWidgets.first?.state)
                Issue.record("Expected planning failure for \(testCase.name), got \(actual)")
            }
        }
    }

    private static func makeInvalidStateTimelineWidgets() -> [(name: String, widget: DashboardWidget)] {
        let position = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let overlapping = [
            DashboardStateMapping(label: "A", tone: .warning, min: 0, max: 10),
            DashboardStateMapping(label: "B", tone: .critical, min: 5, max: 15),
        ]
        return [
            (
                "inline logs",
                DashboardWidget(
                    position: position, kind: .known(.stateTimeline), source: .logs, stateMap: Self.validStateMap
                )
            ),
            (
                "empty state_map",
                DashboardWidget(position: position, kind: .known(.stateTimeline), metric: "probe", stateMap: [])
            ),
            (
                "overlapping ranges",
                DashboardWidget(
                    position: position, kind: .known(.stateTimeline), metric: "probe", stateMap: overlapping
                )
            ),
            (
                "state_map on timeseries",
                DashboardWidget(
                    position: position, kind: .known(.timeseries), metric: "probe", stateMap: Self.validStateMap
                )
            ),
            (
                "state_map on service_graph",
                DashboardWidget(position: position, kind: .known(.serviceGraph), stateMap: Self.validStateMap)
            ),
        ]
    }

    @Test("Bundled state_timeline YAML and golden JSON round-trip identically")
    func yamlGoldenFixtureRoundTrip() throws {
        let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "state_timeline")
        let goldenData = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "state_timeline")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenData)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("state_timeline.golden.json is not a JSON object")
            return
        }
        let expectedCanonical = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        let parsedCanonical = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        #expect(parsedCanonical == expectedCanonical)
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonical)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == expectedCanonical)
    }

    @Test("iPad editor transitions, inspector overlap diagnostics, mutation, and YAML round-trip")
    @MainActor
    func editorTransitionsValidationAndRoundTrip() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "avail", title: "Availability")
        let timelineID = try session.tapAddPaletteWidget(.stateTimeline)
        let seeded = try #require(session.widget(id: timelineID))
        #expect(seeded.aggregation == .last && seeded.stateMap.count == 2)

        try session.updateWidget(id: timelineID) { widget in
            widget.setMetric("service.probe.status")
            try widget.setStateMap([
                DashboardStateMappingDraft(
                    label: "Healthy", tone: .healthy, value: 1,
                    rawObject: [
                        "label": .string("Healthy"), "tone": .string("healthy"),
                        "value": .integer(1), "future_tag": .string("keep"),
                    ]
                ),
                DashboardStateMappingDraft(label: "Down", tone: .critical, value: 0),
            ])
        }
        let edited = try #require(session.widget(id: timelineID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(edited) == .ready)

        try session.updateWidget(id: timelineID) { widget in
            try widget.setStateMap([
                DashboardStateMappingDraft(label: "Degraded", tone: .warning, min: 0.5, max: 1.0),
                DashboardStateMappingDraft(label: "LowerEdge", tone: .info, value: 0.5),
            ])
        }
        let overlapWidget = try #require(session.widget(id: timelineID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            overlapWidget,
            in: session.draft,
            referenceIndex: DashboardInspectorReferenceIndex(draft: session.draft)
        )
        #expect(diagnostics.contains { $0.field == "state_map[1]" && $0.message.contains("overlaps") })

        let toHeatmapPlan = try #require(session.planWidgetTypeSwitch(widgetID: timelineID, to: .heatmap))
        #expect(toHeatmapPlan.knownFieldsToRemove.contains(.stateMap))
        try session.switchWidgetType(id: timelineID, to: .heatmap)
        #expect(try #require(session.widget(id: timelineID)).stateMap.isEmpty)

        try session.switchWidgetType(id: timelineID, to: .stateTimeline)
        #expect(try #require(session.widget(id: timelineID)).stateMap.count == 2)

        let compiled = try session.compile()
        let projectedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(projectedYAML) == compiled.canonicalJSON)
    }
}
