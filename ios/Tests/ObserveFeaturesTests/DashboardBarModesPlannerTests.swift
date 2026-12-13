// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Bar Modes Query Planner")
struct DashboardBarModesPlannerTests {
    private static let now = Date(timeIntervalSince1970: 1_765_195_200)

    @Test("Omits server top for multi-series metric and formula bars while keeping client-side top")
    func omitsServerTopForMultiSeriesBars() throws {
        let metricBar = makeBarWidget(index: 0, metric: "http.requests", groupBy: ["service", "status_class"], top: 5)
        let formulaBar = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.bar), title: "Formula stacked", formula: "a + b", top: 4,
            aggregation: .sum, orientation: .horizontal, barMode: .stackedPercent,
            categoryBy: "service", seriesBy: "status_class"
        )
        let rankedBar = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 2),
            kind: .known(.bar), title: "Ranked bar", metric: "http.latency", groupBy: ["service"],
            top: 3, aggregation: .p99, orientation: .vertical, barMode: .ranked
        )
        let document = makeBoard(widgets: [metricBar, formulaBar, rankedBar])
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.now)

        let metricState = try #require(plan.widgetPlan(at: metricBar.position)?.state)
        guard case .executable(let metricExec) = metricState,
            case .metric(let metricRequest) = metricExec.primaryRequest
        else {
            Issue.record("Expected executable metric request, got \(metricState)")
            return
        }
        #expect(metricRequest.top == nil && metricRequest.groupBy == ["service", "status_class"])
        let resolvedConfig = MetricWidgetResolvedConfig.resolve(
            widget: metricBar, document: document, widgetPlan: plan.widgetPlan(at: metricBar.position)
        )
        #expect(resolvedConfig.top == 5)

        let formulaState = try #require(plan.widgetPlan(at: formulaBar.position)?.state)
        guard case .executable(let formulaExec) = formulaState,
            case .metricBatch(let batchRequest) = formulaExec.primaryRequest
        else {
            Issue.record("Expected executable formula batch request, got \(formulaState)")
            return
        }
        #expect(batchRequest.formulas.last?.top == nil && formulaExec.formulaTarget?.top == 4)

        let rankedState = try #require(plan.widgetPlan(at: rankedBar.position)?.state)
        guard case .executable(let rankedExec) = rankedState,
            case .metric(let rankedRequest) = rankedExec.primaryRequest
        else {
            Issue.record("Expected executable ranked metric request, got \(rankedState)")
            return
        }
        #expect(rankedRequest.top == 3)
    }

    @Test("Rejects invalid bar configurations matching Go fail-closed validation rules")
    func validationParityRejectsInvalidBarWidgets() throws {
        let failingWidgets = makeInvalidBarWidgets()
        let document = makeBoard(widgets: failingWidgets)
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.now)

        for widget in failingWidgets {
            let state = try #require(plan.widgetPlan(at: widget.position)?.state)
            guard case .failed = state else {
                Issue.record("Expected planning failure for widget \(widget.position.widgetIndex), got \(state)")
                continue
            }
        }
    }

    private func makeBarWidget(
        index: Int,
        metric: String,
        groupBy: [String],
        top: Int?
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: index),
            kind: .known(.bar), title: "Requests stacked", metric: metric,
            groupBy: groupBy, top: top, aggregation: .sum,
            orientation: .vertical, barMode: .stacked
        )
    }

    private func makeInvalidBarWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
                kind: .known(.stat), metric: "http.requests", aggregation: .sum, orientation: .vertical
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
                kind: .known(.bar), metric: "http.requests", groupBy: ["service", "status_class"],
                aggregation: .sum, barMode: .ranked, categoryBy: "service"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 2),
                kind: .known(.bar), metric: "http.requests", groupBy: ["service"],
                aggregation: .sum, barMode: .grouped
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 3),
                kind: .known(.bar), metric: "http.requests", groupBy: ["service", "status_class"],
                aggregation: .sum, colourBy: DashboardColourThresholds(warnAbove: 10), barMode: .grouped
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 4),
                kind: .known(.bar), metric: "http.latency", groupBy: ["service", "status_class"],
                aggregation: .p99, barMode: .stacked
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 5),
                kind: .known(.bar), metric: "http.requests", groupBy: ["service", "status_class"],
                barMode: .stackedPercent
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 6),
                kind: .known(.bar), formula: "a + b", aggregation: .sum, barMode: .stacked
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 7),
                kind: .known(.bar), formula: "p99_q * 2", aggregation: .sum,
                barMode: .stacked, categoryBy: "service", seriesBy: "status_class"
            ),
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 8),
                kind: .known(.bar), source: .logs, groupBy: ["service"], barMode: .grouped
            ),
        ]
    }

    private func makeBoard(widgets: [DashboardWidget]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "planner-bar", title: "Planner Bar", project: "api",
            queries: [
                "a": DashboardNamedQuery(metric: "http.a", groupBy: ["service", "status_class"], aggregation: .sum),
                "b": DashboardNamedQuery(metric: "http.b", groupBy: ["status_class", "service"], aggregation: .sum),
                "p99_q": DashboardNamedQuery(
                    metric: "http.latency", groupBy: ["service", "status_class"], aggregation: .p99
                ),
            ],
            sections: [
                DashboardSection(
                    id: "main", title: "Main",
                    rows: [DashboardRow(height: .medium, widgets: widgets)]
                )
            ]
        )
    }
}
