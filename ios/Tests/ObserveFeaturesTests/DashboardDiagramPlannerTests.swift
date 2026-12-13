// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Diagram Query Planner")
struct DashboardDiagramPlannerTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    private func makeDocument(
        widgets: [DashboardWidget],
        project: String? = "checkout-api"
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "diagram-plan",
            title: "Diagram Plan",
            project: project,
            range: "1h",
            variables: [
                DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
            ],
            queries: [
                "checkout_p99": DashboardNamedQuery(
                    metric: "checkout.latency",
                    whereFilters: ["env": "$env"],
                    aggregation: .p99
                ),
                "orders_rate": DashboardNamedQuery(
                    metric: "orders.requests",
                    whereFilters: ["env": "$env"],
                    aggregation: .rate
                ),
                "checkout_errors": DashboardNamedQuery(
                    metric: "checkout.errors",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum
                ),
                "checkout_total": DashboardNamedQuery(
                    metric: "checkout.requests",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum
                ),
                "error_logs": DashboardNamedQuery(
                    source: .logs,
                    levels: [.error],
                    whereFilters: ["env": "$env"]
                ),
            ],
            formulas: [
                "error_rate": "checkout_errors / checkout_total * 100",
                "success_rate": "(checkout_total - checkout_errors) / checkout_total * 100",
            ],
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: [DashboardRow(height: .tall, widgets: widgets)]
                )
            ]
        )
    }

    @Test("Static flowchart without bindings plans to noRequest with zero telemetry queries")
    func staticFlowchartPlansToNoRequest() throws {
        let diagram = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Static flow",
            mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n"
        )
        let plan = DashboardQueryPlanner.compile(document: makeDocument(widgets: [diagram]), now: Self.baseNow)
        #expect(plan.requests.isEmpty)
        let widgetPlan = try #require(plan.widgetPlan(at: diagram.position))
        #expect(widgetPlan.state == .noRequest)
    }

    @Test("Deduplicates identical named queries across bindings and sibling stat widgets")
    func deduplicatesSharedQueriesAcrossBindingsAndSiblings() throws {
        let diagram = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout",
            mermaid: "flowchart LR\n  api[API] orders@--> db[(DB)]\n",
            bindings: [
                DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms"),
                DashboardDiagramBinding(target: "db", query: "checkout_p99", unit: "ms"),
            ]
        )
        let siblingStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.stat),
            title: "Checkout p99",
            query: "checkout_p99",
            unit: "ms"
        )
        let plan = DashboardQueryPlanner.compile(
            document: makeDocument(widgets: [diagram, siblingStat]),
            now: Self.baseNow
        )

        #expect(plan.requests.count == 1)
        let onlyKey = try #require(plan.requests.first)
        #expect(plan.dependentsByRequest[onlyKey] == [diagram.position, siblingStat.position])
        if case .metric(let metricReq) = onlyKey {
            #expect(metricReq.project == "checkout-api")
            #expect(metricReq.name == "checkout.latency")
            #expect(metricReq.whereFilters == [DashboardCanonicalFilter(key: "env", value: "prod")])
        } else {
            Issue.record("Expected metric request")
        }
    }

    @Test("Coalesces formula bindings with sibling formula widgets into a single batch request")
    func coalescesFormulaBindingsWithSiblingFormulaWidgets() throws {
        let diagram = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout",
            mermaid: "flowchart LR\n  api[API] orders@--> db[(DB)]\n",
            bindings: [
                DashboardDiagramBinding(
                    target: "api",
                    label: "err",
                    formula: "error_rate",
                    unit: "%"
                ),
                DashboardDiagramBinding(
                    target: "db",
                    label: "ok",
                    formula: "success_rate",
                    aggregation: .avg,
                    aggregationOrder: .after,
                    unit: "%"
                ),
            ]
        )
        let siblingStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.stat),
            title: "Error rate",
            formula: "error_rate",
            unit: "%"
        )
        let plan = DashboardQueryPlanner.compile(
            document: makeDocument(widgets: [diagram, siblingStat]),
            now: Self.baseNow
        )

        #expect(plan.requests.count == 1)
        guard case .metricBatch(let batchRequest) = plan.requests.first else {
            Issue.record("Expected single coalesced metricBatch request")
            return
        }
        #expect(batchRequest.queries.map(\.name) == ["checkout_errors", "checkout_total"])
        #expect(batchRequest.formulas.count == 2)
    }

    @Test("Fails closed on unsafe, dangling, duplicate, and unsupported Mermaid syntaxes")
    func failsClosedOnInvalidDiagrams() throws {
        let invalidWidgets: [(String, DashboardWidget)] = [
            ("unsafe directive", makeDiagram(mermaid: "%%{init: {'theme': 'dark'}}%%\nflowchart LR\n  a --> b\n")),
            ("unsupported sequence syntax", makeDiagram(mermaid: "sequenceDiagram\n  A->>B: ping\n")),
            (
                "dangling target",
                makeDiagram(
                    mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
                    bindings: [DashboardDiagramBinding(target: "missing", query: "checkout_p99")]
                )
            ),
            (
                "duplicate binding",
                makeDiagram(
                    mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
                    bindings: [
                        DashboardDiagramBinding(target: "api", query: "checkout_p99"),
                        DashboardDiagramBinding(target: "api", query: "checkout_p99"),
                    ]
                )
            ),
            (
                "inverted thresholds",
                makeDiagram(
                    mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
                    bindings: [
                        DashboardDiagramBinding(
                            target: "api",
                            query: "checkout_p99",
                            warnAbove: 500,
                            criticalAbove: 300
                        )
                    ]
                )
            ),
        ]

        for (label, widget) in invalidWidgets {
            let plan = DashboardQueryPlanner.compile(document: makeDocument(widgets: [widget]), now: Self.baseNow)
            let state = try #require(plan.widgetPlan(at: widget.position)?.state)
            if case .failed = state {
                #expect(plan.requests.isEmpty, "Failed diagram '\(label)' must issue zero requests")
            } else {
                Issue.record("Expected .failed for '\(label)', got \(state)")
            }
        }
    }

    private func makeDiagram(
        mermaid: String,
        bindings: [DashboardDiagramBinding] = []
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            mermaid: mermaid,
            bindings: bindings
        )
    }
}
