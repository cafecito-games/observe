// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Service Graph Query Planning & Deduplication")
struct DashboardServiceGraphPlannerTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Inherits board project, overrides project/range, substitutes $variables, and deduplicates limit 0 vs nil")
    func planningInheritanceDeduplicationAndCollapsedSection() {
        let pos0 = DashboardWidgetPosition(sectionID: "visible", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "visible", rowIndex: 0, widgetIndex: 1)
        let pos2 = DashboardWidgetPosition(sectionID: "visible", rowIndex: 0, widgetIndex: 2)
        let posCollapsed = DashboardWidgetPosition(sectionID: "hidden", rowIndex: 0, widgetIndex: 0)
        let document = Self.makeDeduplicationBoard(pos0: pos0, pos1: pos1, pos2: pos2, posCollapsed: posCollapsed)

        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        #expect(plan.requests.count == 2)

        guard
            case .executable(let exec0) = plan.widgetPlan(at: pos0)?.state,
            case .serviceGraph(let req0) = exec0.primaryRequest,
            case .executable(let exec1) = plan.widgetPlan(at: pos1)?.state,
            case .serviceGraph(let req1) = exec1.primaryRequest,
            case .executable(let exec2) = plan.widgetPlan(at: pos2)?.state,
            case .serviceGraph(let req2) = exec2.primaryRequest
        else {
            Issue.record("Expected visible service_graph widgets to compile as executable serviceGraph requests")
            return
        }

        #expect(req0 == req1 && req0.project == "checkout-api" && req0.limit == nil)
        #expect(req0.window == DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-3600), to: Self.baseNow))
        #expect(plan.dependentsByRequest[.serviceGraph(req0)] == [pos0, pos1])
        #expect(DashboardRequestKey.serviceGraph(req0).serverSupportFeature == .serviceGraph)

        #expect(req2.project == "billing-api" && req2.limit == 200)
        #expect(req2.window == DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-900), to: Self.baseNow))
        #expect(plan.widgetPlan(at: posCollapsed)?.state == .collapsed)
    }

    @Test("Fails closed on missing project, unresolved variable, out-of-range limits, and disallowed options")
    func failsClosedOnInvalidServiceGraphWidgets() {
        let posMissingProject = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let posOverLimit = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1)
        let posNegativeLimit = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 2)
        let posUndeclaredVar = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 3)
        let document = Self.makeInvalidBoard(
            posMissingProject: posMissingProject,
            posOverLimit: posOverLimit,
            posNegativeLimit: posNegativeLimit,
            posUndeclaredVar: posUndeclaredVar
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        #expect(plan.requests.isEmpty)
        #expect(
            plan.widgetPlan(at: posMissingProject)?.state
                == .failed(.invalidWidgetConfiguration(reason: "service_graph requires a widget or dashboard project"))
        )
        #expect(
            plan.widgetPlan(at: posOverLimit)?.state
                == .failed(.invalidNumericField(field: "limit", reason: "service_graph returns at most 200 edges"))
        )
        #expect(
            plan.widgetPlan(at: posNegativeLimit)?.state
                == .failed(.invalidNumericField(field: "limit", reason: "limit must be non-negative"))
        )
        #expect(plan.widgetPlan(at: posUndeclaredVar)?.state == .failed(.undeclaredVariables(["missing"])))
    }

    @Test("Rejects every disallowed option on service_graph while allowing valid sibling widgets")
    func rejectsAllDisallowedOptionsWithoutBreakingSiblings() {
        let validSiblingPos = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let badWidgets: [(String, DashboardWidget)] = [
            ("query", Self.makeInvalidWidget(query: "q1")),
            ("formula", Self.makeInvalidWidget(formula: "a + b")),
            ("metric", Self.makeInvalidWidget(metric: "http.requests")),
            ("source", Self.makeInvalidWidget(source: .logs)),
            ("where", Self.makeInvalidWidget(whereFilters: ["env": "prod"])),
            ("group_by", Self.makeInvalidWidget(groupBy: ["service"])),
            ("top", Self.makeInvalidWidget(top: 5)),
            ("agg", Self.makeInvalidWidget(aggregation: .p95)),
            ("step", Self.makeInvalidWidget(step: "1m")),
            ("unit", Self.makeInvalidWidget(unit: "ms")),
            ("compare", Self.makeInvalidWidget(compare: .previousWindow)),
            ("sparkline", Self.makeInvalidWidget(sparkline: true)),
            ("service", Self.makeInvalidWidget(service: "checkout")),
            ("op", Self.makeInvalidWidget(operation: "http.server")),
            ("name", Self.makeInvalidWidget(name: "GET /")),
            ("min_ms", Self.makeInvalidWidget(minimumDurationMilliseconds: 10)),
            ("release", Self.makeInvalidWidget(release: "1.0")),
            ("env", Self.makeInvalidWidget(environment: "prod")),
            ("markdown", Self.makeInvalidWidget(markdown: "hello")),
        ]

        for (label, badWidget) in badWidgets {
            let document = DashboardDocument(
                dashboard: "sg-disallowed-\(label)",
                title: "Disallowed",
                project: "api",
                sections: [
                    DashboardSection(
                        id: "s",
                        title: "S",
                        rows: [
                            DashboardRow(
                                height: .medium,
                                widgets: [
                                    DashboardWidget(position: validSiblingPos, kind: .known(.serviceGraph)),
                                    badWidget,
                                ]
                            )
                        ]
                    )
                ]
            )
            let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
            #expect(plan.requests.count == 1, "Expected valid sibling to plan when '\(label)' is rejected")
            if case .failed = plan.widgetPlan(at: badWidget.position)?.state {
                // Expected fail-closed state.
            } else {
                Issue.record("Expected service_graph widget with disallowed '\(label)' to fail closed")
            }
        }
    }

    private static func makeDeduplicationBoard(
        pos0: DashboardWidgetPosition,
        pos1: DashboardWidgetPosition,
        pos2: DashboardWidgetPosition,
        posCollapsed: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "service-graph-plan",
            title: "Service Graph Plan",
            project: "$proj",
            range: "1h",
            variables: [
                DashboardVariable(name: "proj", values: ["checkout-api", "payments-api"], defaultValue: "checkout-api")
            ],
            sections: [
                DashboardSection(
                    id: "visible",
                    title: "Visible",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(position: pos0, kind: .known(.serviceGraph), limit: nil),
                                DashboardWidget(position: pos1, kind: .known(.serviceGraph), limit: 0),
                                DashboardWidget(
                                    position: pos2,
                                    kind: .known(.serviceGraph),
                                    project: "billing-api",
                                    range: "15m",
                                    limit: 200
                                ),
                            ]
                        )
                    ]
                ),
                DashboardSection(
                    id: "hidden",
                    title: "Collapsed",
                    collapsed: true,
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(position: posCollapsed, kind: .known(.serviceGraph), limit: 25)
                            ]
                        )
                    ]
                ),
            ]
        )
    }

    private static func makeInvalidBoard(
        posMissingProject: DashboardWidgetPosition,
        posOverLimit: DashboardWidgetPosition,
        posNegativeLimit: DashboardWidgetPosition,
        posUndeclaredVar: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "sg-invalid",
            title: "Invalid Service Graph",
            sections: [
                DashboardSection(
                    id: "s",
                    title: "Invalid",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(position: posMissingProject, kind: .known(.serviceGraph)),
                                DashboardWidget(
                                    position: posOverLimit,
                                    kind: .known(.serviceGraph),
                                    project: "api",
                                    limit: 201
                                ),
                                DashboardWidget(
                                    position: posNegativeLimit,
                                    kind: .known(.serviceGraph),
                                    project: "api",
                                    limit: -1
                                ),
                                DashboardWidget(
                                    position: posUndeclaredVar,
                                    kind: .known(.serviceGraph),
                                    project: "$missing"
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private static func makeInvalidWidget(
        query: String? = nil,
        formula: String? = nil,
        metric: String? = nil,
        source: DashboardQuerySource? = nil,
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil,
        aggregation: MetricAggregation? = nil,
        step: String? = nil,
        unit: String? = nil,
        compare: DashboardCompareMode? = nil,
        sparkline: Bool = false,
        service: String? = nil,
        operation: String? = nil,
        name: String? = nil,
        minimumDurationMilliseconds: Double? = nil,
        release: String? = nil,
        environment: String? = nil,
        markdown: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1),
            kind: .known(.serviceGraph),
            project: "api",
            query: query,
            formula: formula,
            source: source,
            metric: metric,
            whereFilters: whereFilters,
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            step: step,
            unit: unit,
            compare: compare,
            sparkline: sparkline,
            service: service,
            operation: operation,
            name: name,
            minimumDurationMilliseconds: minimumDurationMilliseconds,
            release: release,
            environment: environment,
            markdown: markdown
        )
    }
}
