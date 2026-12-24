// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Planner — Variables, Discovery & Project Scoping")
struct DashboardPlannerVariablesTests {
    @Test("Explicit variable selection follows persisted -> default -> first sorted candidate and rejects out-of-set")
    func explicitVariableSelectionFallbackOrder() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let widget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            metric: "api.latency",
            whereFilters: ["env": "$env", "region": "$region"]
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            variables: [
                DashboardVariable(name: "env", values: ["staging", "prod"], defaultValue: "prod"),
                DashboardVariable(name: "region", values: ["us-west", "eu-central", "us-east"]),
            ],
            widgets: [widget]
        )

        let defaultPlan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(defaultPlan.variables.map(\.name) == ["env", "region"])
        #expect(defaultPlan.selectedVariables == ["env": "prod", "region": "eu-central"])

        let persistedPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(selectedVariables: ["env": "staging", "region": "us-west"]),
            now: now
        )
        #expect(persistedPlan.selectedVariables == ["env": "staging", "region": "us-west"])

        let untrustedPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(selectedVariables: ["env": "malicious-env", "region": "mars-1"]),
            now: now
        )
        #expect(untrustedPlan.selectedVariables == ["env": "prod", "region": "eu-central"])
    }

    @Test("from: dimension discovers sorted unique union across referenced metrics scoped to effective project")
    func dimensionDiscoveryProjectScopedAndDeduplicated() {
        let document = makeDimensionDiscoveryDocument()
        let metricNames = [
            DashboardPlannerTestFixtures.metricInfo(
                projectID: "proj-a",
                name: "api.latency",
                attributes: ["service": ["payments", "cart", "payments"]]
            ),
            DashboardPlannerTestFixtures.metricInfo(
                projectID: "proj-other",
                name: "api.latency",
                attributes: ["service": ["other-project-service"]]
            ),
            DashboardPlannerTestFixtures.metricInfo(
                projectID: "proj-a",
                name: "unrelated.metric",
                attributes: ["service": ["unrelated-service"]]
            ),
            DashboardPlannerTestFixtures.metricInfo(
                projectID: "proj-b",
                name: "db.duration",
                attributes: ["service": ["auth", "cart"]]
            ),
            DashboardPlannerTestFixtures.metricInfo(
                projectID: "proj-c",
                name: "secret.metric",
                attributes: ["service": ["secret-service"]]
            ),
        ]

        let plan = DashboardQueryPlanner.compile(
            document: document,
            metricNames: metricNames,
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.variables.first?.candidates == ["auth", "cart", "checkout-api", "payments"])
        #expect(plan.variables.first?.selectedValue == "checkout-api")
        #expect(DashboardQueryPlanner.requiredMetricDiscoveryProjects(for: document) == ["proj-a", "proj-b"])
    }

    private func makeDimensionDiscoveryDocument() -> DashboardDocument {
        let widgetA = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            project: "proj-a",
            metric: "api.latency",
            whereFilters: ["service": "$service"]
        )
        let widgetB = DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            project: "proj-b",
            metric: "db.duration",
            whereFilters: ["service": "$service"]
        )
        return DashboardPlannerTestFixtures.makeSingleSectionDocument(
            project: "unused-board-project",
            variables: [DashboardVariable(name: "service", from: .dimension, defaultValue: "checkout-api")],
            queries: ["unreferenced": DashboardNamedQuery(project: "proj-c", metric: "secret.metric")],
            widgets: [widgetA, widgetB]
        )
    }

    @Test("from: dimension includes declared default when discovery yields no matches")
    func dimensionVariableWithDefaultAndEmptyDiscovery() {
        let widget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            metric: "api.latency",
            whereFilters: ["service": "$service"]
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            variables: [DashboardVariable(name: "service", from: .dimension, defaultValue: "checkout-api")],
            widgets: [widget]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            metricNames: [],
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.variables.first?.candidates == ["checkout-api"])
        #expect(plan.variables.first?.selectedValue == "checkout-api")
        let req = DashboardPlannerTestFixtures.metricRequest(from: plan, at: widget.position)
        #expect(req?.whereFilters == [DashboardCanonicalFilter(key: "service", value: "checkout-api")])
    }

    @Test("Unresolved variable disables dependent widgets without broadening filters while unrelated widgets run")
    func unresolvedVariableIsolation() {
        let dependent = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency",
            whereFilters: ["service": "$service"]
        )
        let independent = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            metric: "api.requests",
            aggregation: .sum
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            variables: [
                DashboardVariable(name: "service", from: .dimension),
                DashboardVariable(name: "unused_dim", from: .dimension),
            ],
            widgets: [dependent, independent]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            metricNames: [],
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.variables[0].status == .unresolved)
        #expect(plan.variables[1].status == .unresolved)
        #expect(plan.selectedVariables.isEmpty)
        #expect(plan.widgetPlan(at: dependent.position)?.state == .failed(.unresolvedVariables(["service"])))
        #expect(plan.widgetPlan(at: dependent.position)?.requestKeys.isEmpty == true)
        #expect(
            DashboardPlannerTestFixtures.metricRequest(from: plan, at: independent.position)?.name == "api.requests")
        #expect(plan.requests.count == 1)
    }

    @Test("Explicit project variable scopes from: dimension discovery and supports metricsByProject")
    func explicitProjectVariableScopesDimensionDiscovery() {
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            project: "$target_project",
            variables: [
                DashboardVariable(name: "service", from: .dimension),
                DashboardVariable(name: "target_project", values: ["slug-a", "slug-b"], defaultValue: "slug-a"),
            ],
            widgets: [
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    metric: "api.latency",
                    whereFilters: ["service": "$service"]
                )
            ]
        )
        let discovery = DashboardMetricDiscovery(
            metricsByProject: [
                "slug-a": [
                    DashboardPlannerTestFixtures.metricInfo(
                        projectID: "uuid-a",
                        name: "api.latency",
                        attributes: ["service": ["orders", "cart"]]
                    )
                ],
                "slug-b": [
                    DashboardPlannerTestFixtures.metricInfo(
                        projectID: "uuid-b",
                        name: "api.latency",
                        attributes: ["service": ["billing"]]
                    )
                ],
            ]
        )
        let now = DashboardPlannerTestFixtures.referenceNow

        let planA = DashboardQueryPlanner.compile(document: document, metricDiscovery: discovery, now: now)
        #expect(planA.variables.map(\.name) == ["service", "target_project"])
        #expect(planA.selectedVariables == ["target_project": "slug-a", "service": "cart"])

        let stateB = DashboardViewerState(selectedVariables: ["target_project": "slug-b", "service": "cart"])
        let planB = DashboardQueryPlanner.compile(
            document: document,
            viewerState: stateB,
            metricDiscovery: discovery,
            now: now
        )
        #expect(planB.selectedVariables == ["target_project": "slug-b", "service": "billing"])
        #expect(DashboardQueryPlanner.requiredMetricDiscoveryProjects(for: document, viewerState: stateB) == ["slug-b"])
    }
}

@Suite("Dashboard Planner — Substitution Escaping & Overrides")
struct DashboardPlannerSubstitutionTests {
    @Test("Substitution supports $$ escaping, single-pass non-recursive expansion, and schema-only fields")
    func substitutionEscapingAndSinglePass() {
        let metricWidget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency",
            whereFilters: [
                "escaped": "$$service-$service",
                "literal_dollar": "$123",
                "nested": "$outer",
            ]
        )
        let noteWidget = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.note),
            markdown: "Runbook for $undeclared_in_markdown"
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            variables: [
                DashboardVariable(name: "service", values: ["checkout"], defaultValue: "checkout"),
                DashboardVariable(name: "outer", values: ["$service"], defaultValue: "$service"),
            ],
            widgets: [metricWidget, noteWidget]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.widgetPlan(at: noteWidget.position)?.state == .noRequest)
        let req = DashboardPlannerTestFixtures.metricRequest(from: plan, at: metricWidget.position)
        #expect(
            req?.whereFilters == [
                DashboardCanonicalFilter(key: "escaped", value: "$service-checkout"),
                DashboardCanonicalFilter(key: "literal_dollar", value: "$123"),
                DashboardCanonicalFilter(key: "nested", value: "$service"),
            ]
        )
    }

    @Test("Widget project override isolates it from an unresolved board-level project variable")
    func widgetProjectOverrideAvoidsUnresolvedBoardProject() {
        let inheriting = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency"
        )
        let overriding = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            project: "checkout-api",
            metric: "api.latency"
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            project: "$missing_proj",
            variables: [DashboardVariable(name: "missing_proj", from: .dimension)],
            widgets: [inheriting, overriding]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            metricNames: [],
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.widgetPlan(at: inheriting.position)?.state == .failed(.unresolvedVariables(["missing_proj"])))
        #expect(
            DashboardPlannerTestFixtures.metricRequest(from: plan, at: overriding.position)?.project == "checkout-api")
    }

    @Test("Duplicate or malformed variable declarations fail closed without affecting unrelated widgets")
    func malformedVariableDeclarationsFailClosed() {
        let badVarWidget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency",
            whereFilters: ["env": "$env"]
        )
        let goodWidget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            metric: "api.requests"
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            variables: [
                DashboardVariable(name: "env", values: ["prod"]),
                DashboardVariable(name: "env", values: ["staging"]),
            ],
            widgets: [badVarWidget, goodWidget]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            now: DashboardPlannerTestFixtures.referenceNow
        )
        #expect(plan.selectedVariables.isEmpty)
        #expect(plan.widgetPlan(at: badVarWidget.position)?.state == .failed(.unresolvedVariables(["env"])))
        #expect(DashboardPlannerTestFixtures.metricRequest(from: plan, at: goodWidget.position)?.name == "api.requests")
    }
}
