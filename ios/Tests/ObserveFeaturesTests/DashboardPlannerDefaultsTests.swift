// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Planner — Defaults, Widgets, Alerts, Compare & Clock")
struct DashboardPlannerDefaultsTests {
    @Test(
        "Go duration parser accepts positive valid durations and rejects invalid values",
        arguments: [
            ("10s", 10.0 as TimeInterval?),
            ("30s", 30.0),
            ("1m", 60.0),
            ("1h", 3_600.0),
            ("1h30m", 5_400.0),
            ("500ms", 0.5),
            ("1.5m", 90.0),
            ("+2m30s", 150.0),
            ("0s", nil),
            ("0", nil),
            ("-5m", nil),
            ("", nil),
            (" 1h ", nil),
            ("7d", nil),
            ("bogus", nil),
            ("999999999999999999h", nil),
        ]
    )
    func durationParserTable(raw: String, expected: TimeInterval?) {
        #expect(DashboardDurationParser.parsePositiveDuration(raw) == expected)
    }

    @Test("Board defaults apply 1h range and 30s refresh when omitted and allow viewer range override")
    func boardDefaultsAndViewerRangeOverride() {
        let widget = DashboardPlannerTestFixtures.makeMetricWidget(.stat, metric: "api.latency")
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "",
            refresh: "",
            widgets: [widget]
        )
        let now = DashboardPlannerTestFixtures.referenceNow

        let defaultPlan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(defaultPlan.resolvedRange == .relative(3_600))
        #expect(defaultPlan.refreshInterval == 30)
        #expect(defaultPlan.rangeError == nil)
        #expect(defaultPlan.refreshError == nil)
        #expect(
            defaultPlan.resolvedBoardWindow
                == DashboardAbsoluteWindow(from: now.addingTimeInterval(-3_600), to: now)
        )

        let overrideRange = TimeRange.relative(6 * 3_600)
        let overridePlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(rangeOverride: overrideRange),
            now: now
        )
        #expect(overridePlan.resolvedRange == overrideRange)
        #expect(
            overridePlan.resolvedBoardWindow
                == DashboardAbsoluteWindow(from: now.addingTimeInterval(-6 * 3_600), to: now)
        )
    }

    @Test("Widget overrides take precedence over named query overrides and board defaults")
    func inheritancePrecedence() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let document = makeInheritanceDocument()
        let inheritingPos = DashboardPlannerTestFixtures.position(widget: 0)
        let overridingPos = DashboardPlannerTestFixtures.position(widget: 1)
        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 2)

        let inheritedReq = DashboardPlannerTestFixtures.metricRequest(from: plan, at: inheritingPos)
        #expect(inheritedReq?.project == "query-proj")
        #expect(inheritedReq?.window == DashboardAbsoluteWindow(from: now.addingTimeInterval(-6 * 3_600), to: now))
        #expect(inheritedReq?.step == 300)
        #expect(inheritedReq?.aggregations == [.p95])
        #expect(inheritedReq?.groupBy == ["service"])
        #expect(inheritedReq?.top == 5)
        #expect(
            inheritedReq?.whereFilters == [
                DashboardCanonicalFilter(key: "env", value: "staging"),
                DashboardCanonicalFilter(key: "region", value: "us-east"),
            ]
        )

        let overriddenReq = DashboardPlannerTestFixtures.metricRequest(from: plan, at: overridingPos)
        #expect(overriddenReq?.project == "widget-proj")
        #expect(overriddenReq?.window == DashboardAbsoluteWindow(from: now.addingTimeInterval(-2 * 3_600), to: now))
        #expect(overriddenReq?.step == 60)
        #expect(overriddenReq?.aggregations == [.p99])
        #expect(overriddenReq?.groupBy == ["route"])
        #expect(overriddenReq?.top == 3)
        #expect(
            overriddenReq?.whereFilters == [
                DashboardCanonicalFilter(key: "env", value: "prod"),
                DashboardCanonicalFilter(key: "region", value: "us-east"),
                DashboardCanonicalFilter(key: "tier", value: "edge"),
            ]
        )
    }

    private func makeInheritanceDocument() -> DashboardDocument {
        let namedQuery = DashboardNamedQuery(
            project: "query-proj",
            source: .metrics,
            metric: "api.latency",
            whereFilters: ["env": "staging", "region": "us-east"],
            groupBy: ["service"],
            top: 5,
            aggregation: .p95,
            step: "5m",
            range: "6h"
        )
        let inheriting = DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            query: "latency"
        )
        let overriding = DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            project: "widget-proj",
            range: "2h",
            query: "latency",
            whereFilters: ["env": "prod", "tier": "edge"],
            groupBy: ["route"],
            top: 3,
            aggregation: .p99,
            step: "1m"
        )
        return DashboardPlannerTestFixtures.makeSingleSectionDocument(
            project: "board-proj",
            range: "1h",
            queries: ["latency": namedQuery],
            widgets: [inheriting, overriding]
        )
    }

    @Test("All 17 widget types in complete v1 fixture compile cleanly with referential integrity")
    func completeV1FixtureCoversAllSeventeenWidgetTypes() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let plan = DashboardQueryPlanner.compile(
            document: record.document,
            viewerState: DashboardViewerState(sectionExpansionOverrides: ["deep-dive": true]),
            metricNames: [
                DashboardPlannerTestFixtures.metricInfo(
                    projectID: "checkout-api",
                    name: "api.latency",
                    attributes: ["service": ["checkout-api", "payments-api"]]
                )
            ],
            now: DashboardPlannerTestFixtures.referenceNow
        )

        let expectedLegacyTypes = Set(DashboardWidgetType.allCases).subtracting([
            .pie, .calendarHeatmap, .statusGrid, .funnel, .geoMap, .diagram, .stateTimeline, .treemap, .scatter,
        ])
        #expect(Set(plan.allWidgets.compactMap(\.kind.knownType)) == expectedLegacyTypes)
        for widget in plan.allWidgets {
            switch widget.kind.knownType {
            case .meter:
                verifyCompleteV1FormulaMeter(widget)
            case .histogram, .boxPlot:
                assertDistributionPlan(widget)
            case .note:
                #expect(widget.state == .noRequest)
            case .some:
                if case .executable = widget.state {
                    // Expected executable state for supported v1 widget types.
                } else {
                    Issue.record("Expected executable state for \(widget.kind.rawType), got \(widget.state)")
                }
            case .none:
                Issue.record("Unexpected unknown widget in v1 fixture")
            }
        }

        #expect(plan.dependentsByRequest[.alerts(CanonicalAlertRequest())]?.count == 2)
        #expect(Set(plan.requests).count == plan.requests.count)
        for widget in plan.allWidgets {
            for key in widget.requestKeys {
                #expect(plan.requests.contains(key))
                #expect(plan.dependentsByRequest[key]?.contains(widget.position) == true)
            }
        }
    }

    private func assertDistributionPlan(_ widget: DashboardWidgetPlan) {
        if case .executable(let execution) = widget.state, case .metricDistribution = execution.primaryRequest {
            return
        }
        Issue.record("Expected metricDistribution executable state for \(widget.kind.rawType), got \(widget.state)")
    }

    private func verifyCompleteV1FormulaMeter(_ widget: DashboardWidgetPlan) {
        guard case .executable(let execution) = widget.state,
            case .metricBatch(let batch) = execution.primaryRequest
        else {
            Issue.record("Expected executable batch plan for formula meter, got \(widget.state)")
            return
        }
        #expect(batch.queries.map(\.name) == ["errors", "total"])
        #expect(batch.formulas.count == 1)
        #expect(batch.formulas[0].name == "error_rate")
        #expect(batch.formulas[0].output == .scalar)
        #expect(batch.formulas[0].aggregation == .sum)
        #expect(batch.formulas[0].aggregationOrder == .after)
        #expect(execution.formulaTarget?.primaryFormulaName == "error_rate")
    }

    @Test("Alert ruleset filtering requires exact 'ruleset/' prefix and never matches unqualified IDs")
    func alertRulesetPrefixMatching() {
        let snapshot = AlertsSnapshot(
            states: [
                DashboardPlannerTestFixtures.makeAlertState(ruleID: "checkout/high-p99", status: .firing),
                DashboardPlannerTestFixtures.makeAlertState(
                    ruleID: "checkout/slow-db",
                    status: .pending,
                    severity: .warning
                ),
                DashboardPlannerTestFixtures.makeAlertState(
                    ruleID: "checkout/ok-rule",
                    status: .ok,
                    severity: .info
                ),
                DashboardPlannerTestFixtures.makeAlertState(ruleID: "checkout-api/high-p99", status: .firing),
                DashboardPlannerTestFixtures.makeAlertState(ruleID: "checkout", status: .firing),
                DashboardPlannerTestFixtures.makeAlertState(ruleID: "unqualified-rule", status: .firing),
            ],
            history: []
        )

        let statusFilter = DashboardAlertFilter(ruleset: "checkout")
        #expect(statusFilter.matches(ruleID: "checkout/high-p99"))
        #expect(!statusFilter.matches(ruleID: "checkout-api/high-p99"))
        #expect(!statusFilter.matches(ruleID: "checkout"))
        #expect(!statusFilter.matches(ruleID: "unqualified-rule"))
        #expect(
            statusFilter.filterStates(from: snapshot).map(\.ruleID) == [
                "checkout/high-p99", "checkout/slow-db", "checkout/ok-rule",
            ]
        )

        let listFilter = DashboardAlertFilter(ruleset: "checkout", states: [.pending, .firing], limit: 1)
        #expect(listFilter.states == [.firing, .pending])
        #expect(listFilter.filterStates(from: snapshot).map(\.ruleID) == ["checkout/high-p99"])
    }
}

@Suite("Dashboard Planner — Previous Window & Clock Alignment")
struct DashboardPlannerWindowTests {
    @Test("compare: previous_window emits exact preceding equal-duration window and coalesces current window")
    func previousWindowComparisonMetricAndAbsolute() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let statCompare = DashboardPlannerTestFixtures.makeMetricWidget(
            .stat,
            position: DashboardPlannerTestFixtures.position(widget: 0),
            metric: "api.latency",
            aggregation: .p99,
            compare: .previousWindow
        )
        let sibling = DashboardPlannerTestFixtures.makeMetricWidget(
            .timeseries,
            position: DashboardPlannerTestFixtures.position(widget: 1),
            metric: "api.latency",
            aggregation: .p99
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            widgets: [statCompare, sibling]
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 2)
        guard case .executable(let statExec) = plan.widgetPlan(at: statCompare.position)?.state,
            case .metric(let currentReq) = statExec.primaryRequest,
            case .metric(let previousReq) = statExec.previousWindowRequest
        else {
            Issue.record("Expected primary and previous metric requests")
            return
        }

        #expect(currentReq.window == DashboardAbsoluteWindow(from: now.addingTimeInterval(-3_600), to: now))
        #expect(
            previousReq.window
                == DashboardAbsoluteWindow(from: now.addingTimeInterval(-7_200), to: now.addingTimeInterval(-3_600))
        )
        #expect(statExec.primaryRequest != statExec.previousWindowRequest)
        #expect(plan.dependentsByRequest[statExec.primaryRequest] == [statCompare.position, sibling.position])
        #expect(plan.dependentsByRequest[statExec.previousWindowRequest!] == [statCompare.position])

        let absFrom = now.addingTimeInterval(-9_000)
        let absPlan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(rangeOverride: .absolute(from: absFrom, to: now)),
            now: now
        )
        guard case .executable(let absExec) = absPlan.widgetPlan(at: statCompare.position)?.state,
            case .metric(let absPrevious) = absExec.previousWindowRequest
        else {
            Issue.record("Expected previous window for absolute override")
            return
        }
        #expect(absPrevious.window == DashboardAbsoluteWindow(from: absFrom.addingTimeInterval(-9_000), to: absFrom))
    }

    @Test("Log-backed stat with compare: previous_window emits distinct preceding log window")
    func previousWindowComparisonLogBackedStat() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let logStat = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.stat),
            source: .logs,
            compare: .previousWindow,
            levels: [.error]
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "30m",
            widgets: [logStat]
        )
        let plan = DashboardQueryPlanner.compile(document: document, now: now)
        #expect(plan.requests.count == 2)
        guard case .executable(let exec) = plan.widgetPlan(at: logStat.position)?.state,
            case .log(let current) = exec.primaryRequest,
            case .log(let previous) = exec.previousWindowRequest
        else {
            Issue.record("Expected primary and previous log requests")
            return
        }
        #expect(current.window == DashboardAbsoluteWindow(from: now.addingTimeInterval(-1_800), to: now))
        #expect(
            previous.window
                == DashboardAbsoluteWindow(
                    from: now.addingTimeInterval(-3_600),
                    to: now.addingTimeInterval(-1_800)
                )
        )
    }

    @Test("Injected clock is sampled once per compile so every relative window aligns deterministically")
    func oneClockAlignmentAndDeterminism() {
        let start = DashboardPlannerTestFixtures.referenceNow
        let clock = AdvancingTestClock(start: start)

        let widgets = [
            DashboardPlannerTestFixtures.makeMetricWidget(
                .stat,
                position: DashboardPlannerTestFixtures.position(widget: 0),
                metric: "api.latency"
            ),
            DashboardWidget(position: DashboardPlannerTestFixtures.position(widget: 1), kind: .known(.logVolume)),
            DashboardWidget(position: DashboardPlannerTestFixtures.position(widget: 2), kind: .known(.transactions)),
            DashboardWidget(position: DashboardPlannerTestFixtures.position(widget: 3), kind: .known(.sessionHealth)),
        ]
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(range: "1h", widgets: widgets)

        let plan = DashboardQueryPlanner.compile(document: document, clock: { clock.next() })
        #expect(clock.callCount == 1)
        #expect(plan.compiledAt == start)

        let expectedWindow = DashboardAbsoluteWindow(from: start.addingTimeInterval(-3_600), to: start)
        for request in plan.requests {
            switch request {
            case .metric(let req):
                #expect(req.window == expectedWindow)
                #expect(req.metricQuery.timeRange == expectedWindow.timeRange)
            case .metricDistribution(let req):
                #expect(req.window == expectedWindow)
                #expect(req.distributionQuery.timeRange == expectedWindow.timeRange)
            case .metricBatch(let req):
                #expect(req.window == expectedWindow)
                #expect(req.batchMetricsRequest.timeRange == expectedWindow.timeRange)
            case .log(let req):
                #expect(req.window == expectedWindow)
                #expect(req.logQuery.timeRange == expectedWindow.timeRange)
            case .transactions(let req):
                #expect(req.window == expectedWindow)
                #expect(req.transactionQuery.timeRange == expectedWindow.timeRange)
            case .serviceGraph(let req):
                #expect(req.window == expectedWindow)
                #expect(req.serviceGraphQuery.timeRange == expectedWindow.timeRange)
            case .sessions(let req):
                #expect(req.window == expectedWindow)
                #expect(req.sessionQuery.timeRange == expectedWindow.timeRange)
            case .logStream, .issues, .alerts:
                Issue.record("Unexpected request family \(request)")
            }
        }
        #expect(plan == DashboardQueryPlanner.compile(document: document, now: start))
    }
}
