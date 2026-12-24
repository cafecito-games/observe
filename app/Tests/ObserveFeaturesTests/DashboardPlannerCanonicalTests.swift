// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Planner — Canonical Equality & Collapsed Sections")
struct DashboardPlannerCanonicalTests {
    @Test("Identical effective metric queries coalesce regardless of dictionary, group_by, or aggs order")
    func canonicalMetricCoalescing() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let widgetA = DashboardPlannerTestFixtures.makeMetricWidget(
            .quantileBand,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            range: "1h",
            metric: "api.latency",
            whereFilters: ["service": "checkout", "env": "prod", "region": "us-east"],
            groupBy: ["route", "service"],
            top: 0,
            aggregations: [.p99, .p50, .p90],
            step: "60s"
        )
        let widgetB = DashboardPlannerTestFixtures.makeMetricWidget(
            .quantileBand,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            range: "60m",
            metric: "api.latency",
            whereFilters: ["region": "us-east", "env": "prod", "service": "checkout"],
            groupBy: ["service", "route"],
            top: nil,
            aggregations: [],
            step: nil
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(widgets: [widgetA, widgetB])

        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 1)
        #expect(plan.dependentsByRequest[plan.requests[0]] == [widgetA.position, widgetB.position])
    }

    @Test("Linear and radial meters sharing identical metric queries coalesce to one CanonicalMetricRequest")
    func linearAndRadialMetersCoalesceMetricRequests() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let linearMeter = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.meter),
            title: "Linear pool",
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            of: 20,
            style: .linear
        )
        let radialMeter = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.meter),
            title: "Radial pool",
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            of: 20,
            style: .radial
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            widgets: [linearMeter, radialMeter]
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 1)
        #expect(
            plan.dependentsByRequest[plan.requests[0]] == [linearMeter.position, radialMeter.position]
        )
    }

    @Test("Metric queries differing in any effective parameter produce distinct canonical keys")
    func metricParameterDifferencesPreventCoalescing() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let base = makeVariantWidget(index: 0)
        let variants: [(String, DashboardWidget)] = [
            ("project", makeVariantWidget(index: 1, project: "proj-b")),
            ("metric", makeVariantWidget(index: 1, metric: "api.requests")),
            ("range", makeVariantWidget(index: 1, range: "2h")),
            ("step", makeVariantWidget(index: 1, step: "5m")),
            ("agg", makeVariantWidget(index: 1, agg: .p99)),
            ("where", makeVariantWidget(index: 1, env: "staging")),
            ("group_by", makeVariantWidget(index: 1, groupBy: ["region"])),
            ("top", makeVariantWidget(index: 1, top: 10)),
        ]

        for (label, variant) in variants {
            let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(widgets: [base, variant])
            let plan = DashboardQueryPlanner.compile(document: doc, now: now)
            #expect(plan.requests.count == 2, "Expected distinct keys when differing in \(label)")
        }
    }

    @Test("Log, log_stream, issue, alert, transaction, and session families canonicalize cleanly")
    func allNonMetricRequestFamiliesCanonicalize() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let widgets = makeNonMetricFamilyWidgets()
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(widgets: widgets)
        let plan = DashboardQueryPlanner.compile(document: document, now: now)

        #expect(plan.requests.count == 6)
        #expect(plan.unaryRequests.count == 5)
        #expect(plan.streamRequests.count == 1)

        assertCanonicalLogAndStream(plan: plan, logPos: widgets[0].position, streamPos: widgets[2].position)
    }

    @Test("Collapsed sections emit zero dependencies and re-expansion restores canonical dependencies")
    func collapsedSectionsExcludeWorkAndReExpansionRestores() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let deepMetric = DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(sectionID: "deep-dive", row: 0, widget: 0),
            metric: "api.latency",
            aggregation: .p99
        )
        let document = makeTwoSectionDocument(deepMetric: deepMetric)

        let initialPlan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(initialPlan.expandedSectionIDs == ["overview"])
        #expect(initialPlan.requests.count == 1)
        #expect(initialPlan.streamRequests.isEmpty)
        #expect(initialPlan.widgetPlan(at: deepMetric.position)?.state == .collapsed)
        #expect(initialPlan.widgetPlan(at: deepMetric.position)?.requestKeys.isEmpty == true)

        let expandedPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(sectionExpansionOverrides: ["deep-dive": true]),
            now: now
        )
        #expect(expandedPlan.expandedSectionIDs == ["overview", "deep-dive"])
        #expect(expandedPlan.requests.count == 4)
        #expect(expandedPlan.streamRequests.count == 1)

        let reCollapsedPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(sectionExpansionOverrides: ["deep-dive": false]),
            now: now
        )
        #expect(reCollapsedPlan == initialPlan)

        let allCollapsedPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(sectionExpansionOverrides: ["overview": false, "deep-dive": false]),
            now: now
        )
        #expect(allCollapsedPlan.requests.isEmpty)
        #expect(allCollapsedPlan.expandedSectionIDs.isEmpty)
    }

    private func makeVariantWidget(
        index: Int,
        project: String = "proj-a",
        metric: String = "api.latency",
        range: String = "1h",
        step: String = "1m",
        agg: MetricAggregation = .p95,
        env: String = "prod",
        groupBy: [String] = ["service"],
        top: Int = 5
    ) -> DashboardWidget {
        DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(widget: index),
            project: project,
            range: range,
            metric: metric,
            whereFilters: ["env": env],
            groupBy: groupBy,
            top: top,
            aggregation: agg,
            step: step
        )
    }

    private func makeNonMetricFamilyWidgets() -> [DashboardWidget] {
        makeLogAndIssueWidgets() + makeAlertTxAndSessionWidgets()
    }
}

extension DashboardPlannerCanonicalTests {
    private func makeLogAndIssueWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 0),
                kind: .known(.logVolume),
                whereFilters: ["service": "api", "env": "prod", "region": "us-east", "tier": "web"],
                levels: [.fatal, .error, .error],
                search: "timeout"
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 1),
                kind: .known(.stat),
                source: .logs,
                whereFilters: ["tier": "web", "environment": "prod", "region": "us-east", "service": "api"],
                levels: [.error, .fatal],
                search: "timeout"
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 2),
                kind: .known(.logStream),
                whereFilters: ["service": "api", "env": "prod"],
                levels: [.error, .fatal],
                search: "timeout",
                limit: 50
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 3),
                kind: .known(.issueList),
                status: .unresolved,
                level: .error,
                orderBy: .events,
                service: "api",
                limit: 0
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 4),
                kind: .known(.issueList),
                status: .unresolved,
                level: .error,
                orderBy: .firstSeen,
                service: "api",
                limit: 10
            ),
        ]
    }

    private func makeAlertTxAndSessionWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 5),
                kind: .known(.alertStatus),
                ruleset: "checkout"
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 6),
                kind: .known(.alertList),
                ruleset: "payments",
                states: [.firing]
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 7),
                kind: .known(.transactions),
                service: "api",
                operation: "http.server",
                name: "POST /checkout",
                minimumDurationMilliseconds: 100,
                limit: 10
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 8),
                kind: .known(.transactions),
                service: "api",
                operation: "http.server",
                name: "POST /checkout",
                minimumDurationMilliseconds: 100,
                limit: 10
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 9),
                kind: .known(.sessionHealth),
                release: "1.0.0",
                environment: "prod"
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 10),
                kind: .known(.sessionHealth),
                release: "1.0.0",
                environment: "prod"
            ),
        ]
    }

    private func assertCanonicalLogAndStream(
        plan: DashboardQueryPlan,
        logPos: DashboardWidgetPosition,
        streamPos: DashboardWidgetPosition
    ) {
        if case .executable(let logExec) = plan.widgetPlan(at: logPos)?.state {
            if case .log(let logReq) = logExec.primaryRequest {
                #expect(logReq.service == "api")
                #expect(logReq.environment == "prod")
                #expect(logReq.levels == [.error, .fatal])
                #expect(
                    logReq.attributes == [
                        DashboardCanonicalFilter(key: "region", value: "us-east"),
                        DashboardCanonicalFilter(key: "tier", value: "web"),
                    ]
                )
                #expect(logReq.logQuery.service == "api")
                #expect(logReq.logQuery.environment == "prod")
            } else {
                Issue.record("Expected unary log request")
            }
        } else {
            Issue.record("Expected executable log widget")
        }

        if case .executable(let streamExec) = plan.widgetPlan(at: streamPos)?.state {
            if case .logStream(let streamReq) = streamExec.primaryRequest {
                #expect(streamReq.logQuery.timeRange == nil)
                #expect(streamReq.effectiveBufferLimit == 50)
            } else {
                Issue.record("Expected logStream request")
            }
        } else {
            Issue.record("Expected executable logStream widget")
        }
    }

    private func makeTwoSectionDocument(deepMetric: DashboardWidget) -> DashboardDocument {
        let overviewWidget = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(sectionID: "overview", row: 0, widget: 0),
            metric: "api.requests",
            aggregation: .rate
        )
        let deepAlert = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(sectionID: "deep-dive", row: 0, widget: 1),
            kind: .known(.alertList),
            states: [.firing]
        )
        let deepStream = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(sectionID: "deep-dive", row: 0, widget: 2),
            kind: .known(.logStream)
        )
        return DashboardPlannerTestFixtures.makeDocument(
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    collapsed: false,
                    rows: [DashboardRow(height: .compact, widgets: [overviewWidget])]
                ),
                DashboardSection(
                    id: "deep-dive",
                    title: "Deep dive",
                    collapsed: true,
                    rows: [DashboardRow(height: .medium, widgets: [deepMetric, deepAlert, deepStream])]
                ),
            ]
        )
    }
}
