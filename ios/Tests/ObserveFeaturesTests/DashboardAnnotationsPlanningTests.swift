// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Annotations — Planning, Coalescing & Deduplication")
struct DashboardAnnotationsPlanningTests {
    private static let now = Date(timeIntervalSince1970: 1_765_200_000)

    internal static func makeAnnotatedDocument(
        variables: [DashboardVariable] = [],
        project: String? = "prod-api",
        queries: [String: DashboardNamedQuery]? = nil,
        formulas: [String: String] = [:],
        widgets: [DashboardWidget]
    ) -> DashboardDocument {
        let defaultQueries: [String: DashboardNamedQuery] = [
            "latency": DashboardNamedQuery(source: .metrics, metric: "http.server.duration", aggregation: .p99),
            "errors": DashboardNamedQuery(source: .metrics, metric: "http.server.errors", aggregation: .rate),
            "requests": DashboardNamedQuery(source: .metrics, metric: "http.server.requests", aggregation: .rate),
            "deploys": DashboardNamedQuery(
                source: .logs,
                whereFilters: ["event_type": "deployment", "env": "$env"],
                range: "24h"
            ),
            "incidents": DashboardNamedQuery(
                source: .logs,
                levels: [.error],
                whereFilters: ["event_type": "incident"]
            ),
        ]
        return DashboardDocument(
            version: 1,
            dashboard: "annotated-board",
            title: "Annotated Board",
            project: project,
            range: "1h",
            refresh: "30s",
            variables: variables,
            queries: queries ?? defaultQueries,
            formulas: formulas,
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [DashboardRow(height: .medium, widgets: widgets)]
                )
            ]
        )
    }

    @Test("Deduplicates shared annotation log requests across two timeseries widgets and inherits project & window")
    func deduplicatesSharedAnnotationsAndInheritsProjectAndWindow() throws {
        let pos0 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)
        let doc = Self.makeAnnotatedDocument(
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            widgets: [
                DashboardWidget(
                    position: pos0,
                    kind: .known(.timeseries),
                    title: "Latency",
                    query: "latency",
                    whereFilters: ["route": "/checkout"],
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment, limit: 75)]
                ),
                DashboardWidget(
                    position: pos1,
                    kind: .known(.timeseries),
                    title: "Errors",
                    query: "errors",
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment, limit: 75)]
                ),
            ]
        )

        let plan = DashboardQueryPlanner.compile(
            document: doc,
            viewerState: DashboardViewerState(selectedVariables: ["env": "staging"]),
            now: Self.now
        )

        let logRequests = plan.requests.compactMap { key -> CanonicalLogRequest? in
            if case .log(let request) = key { return request }
            return nil
        }
        #expect(logRequests.count == 1)
        let sharedLog = try #require(logRequests.first)
        #expect(sharedLog.project == "prod-api")
        #expect(sharedLog.environment == "staging")
        #expect(sharedLog.attributes == [DashboardCanonicalFilter(key: "event_type", value: "deployment")])
        #expect(sharedLog.limit == 75)
        #expect(sharedLog.window.from == Self.now.addingTimeInterval(-3_600))
        #expect(sharedLog.window.to == Self.now)
        #expect(plan.dependentsByRequest[.log(sharedLog)] == [pos0, pos1])
    }

    @Test("Preserves annotations across formula batch coalescing and resolves widget project precedence")
    func preservesAnnotationsAcrossFormulaBatchCoalescing() {
        let pos0 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)
        let doc = Self.makeAnnotatedDocument(
            project: "board-project",
            queries: [
                "errors": DashboardNamedQuery(source: .metrics, metric: "http.errors", aggregation: .rate),
                "requests": DashboardNamedQuery(source: .metrics, metric: "http.requests", aggregation: .rate),
                "deploys": DashboardNamedQuery(
                    project: "query-project",
                    source: .logs,
                    whereFilters: ["event_type": "deployment"]
                ),
            ],
            formulas: ["err_rate": "errors / requests"],
            widgets: [
                DashboardWidget(
                    position: pos0,
                    kind: .known(.timeseries),
                    project: "widget-project",
                    formula: "err_rate",
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
                ),
                DashboardWidget(
                    position: pos1,
                    kind: .known(.timeseries),
                    formula: "errors * 100",
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
                ),
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        guard case .executable(let exec0) = plan.widgetPlan(at: pos0)?.state,
            case .executable(let exec1) = plan.widgetPlan(at: pos1)?.state
        else {
            Issue.record("Expected both formula widgets to compile as executable")
            return
        }
        #expect(exec0.annotations.count == 1)
        #expect(exec1.annotations.count == 1)
        #expect(exec0.annotations[0].request.project == "widget-project")
        #expect(exec1.annotations[0].request.project == "query-project")
        #expect(exec0.annotations[0].request.project != "unrelated-project")
        #expect(plan.requests.contains(.log(exec0.annotations[0].request)))
        #expect(plan.requests.contains(.log(exec1.annotations[0].request)))
    }

    @Test("Rejects invalid annotation sources, duplicates, non-timeseries widgets, and bad fields fail-closed")
    func rejectsInvalidAnnotationConfigurationsInPlanner() {
        let pos = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        for entry in Self.invalidAnnotationWidgets(at: pos) {
            let doc = Self.makeAnnotatedDocument(
                formulas: ["err_rate": "errors / requests"],
                widgets: [entry.widget]
            )
            let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
            let state = plan.widgetPlan(at: pos)?.state
            if case .failed = state {
                continue
            }
            Issue.record("Expected planning failure for \(entry.name), got \(String(describing: state))")
        }
    }

    private static func invalidAnnotationWidgets(
        at pos: DashboardWidgetPosition
    ) -> [(name: String, widget: DashboardWidget)] {
        let makeTS: ([DashboardWidgetAnnotation]) -> DashboardWidget = { annotations in
            DashboardWidget(position: pos, kind: .known(.timeseries), query: "latency", annotations: annotations)
        }
        return [
            (
                "non-timeseries",
                DashboardWidget(
                    position: pos,
                    kind: .known(.stat),
                    query: "latency",
                    annotations: [DashboardWidgetAnnotation(query: "incidents", kind: .incident)]
                )
            ),
            (
                "service_graph with annotations",
                DashboardWidget(
                    position: pos,
                    kind: .known(.serviceGraph),
                    annotations: [DashboardWidgetAnnotation(query: "incidents", kind: .incident)]
                )
            ),
            ("undeclared query", makeTS([DashboardWidgetAnnotation(query: "missing_logs", kind: .deployment)])),
            ("metric query", makeTS([DashboardWidgetAnnotation(query: "latency", kind: .deployment)])),
            ("formula reference", makeTS([DashboardWidgetAnnotation(query: "err_rate", kind: .deployment)])),
            (
                "duplicate query",
                makeTS([
                    DashboardWidgetAnnotation(query: "incidents", kind: .incident),
                    DashboardWidgetAnnotation(query: "incidents", kind: .deployment),
                ])
            ),
            (
                "invalid label_field",
                makeTS([DashboardWidgetAnnotation(query: "incidents", kind: .incident, labelField: "attr.")])
            ),
            (
                "control-char label",
                makeTS([DashboardWidgetAnnotation(query: "incidents", kind: .incident, label: "Bad\u{202E}Label")])
            ),
            ("limit > 200", makeTS([DashboardWidgetAnnotation(query: "incidents", kind: .incident, limit: 201)])),
        ]
    }
}
