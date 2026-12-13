// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Time Series Compare — Planner, Deduplication & Coalescing")
struct DashboardTimeSeriesComparePlannerTests {
    private static let now = DashboardPlannerTestFixtures.referenceNow
    private static let weekSeconds: TimeInterval = 168 * 3_600

    private struct SampleBoard {
        let doc: DashboardDocument
        let metricPos: DashboardWidgetPosition
        let logPos: DashboardWidgetPosition
        let formulaPos: DashboardWidgetPosition
    }

    private static func sampleCompareQueries() -> [String: DashboardNamedQuery] {
        [
            "req_metric": DashboardNamedQuery(
                metric: "http.requests",
                whereFilters: ["env": "$env"],
                groupBy: ["service"],
                aggregation: .rate,
                step: "1m"
            ),
            "err_metric": DashboardNamedQuery(
                metric: "http.errors",
                whereFilters: ["env": "$env"],
                groupBy: ["service"],
                aggregation: .rate,
                step: "1m"
            ),
            "err_logs": DashboardNamedQuery(
                source: .logs,
                levels: [.error],
                whereFilters: ["env": "$env"],
                step: "1m"
            ),
        ]
    }

    private static func sampleCompareBoard() -> SampleBoard {
        let metricPos = DashboardPlannerTestFixtures.position(row: 0, widget: 0)
        let logPos = DashboardPlannerTestFixtures.position(row: 0, widget: 1)
        let formulaPos = DashboardPlannerTestFixtures.position(row: 0, widget: 2)
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: sampleCompareQueries(),
            widgets: [
                DashboardWidget(
                    position: metricPos,
                    kind: .known(.timeseries),
                    query: "req_metric",
                    top: 5,
                    compare: .offset("168h")
                ),
                DashboardWidget(
                    position: logPos,
                    kind: .known(.timeseries),
                    query: "err_logs",
                    compare: .previousWindow
                ),
                DashboardWidget(
                    position: formulaPos,
                    kind: .known(.timeseries),
                    formula: "err_metric / req_metric",
                    compare: .offset("168h")
                ),
            ]
        )
        return SampleBoard(doc: doc, metricPos: metricPos, logPos: logPos, formulaPos: formulaPos)
    }

    @Test("Metric and log timeseries plan shifted baseline requests with identical filters and step")
    func plansShiftedMetricAndLogBaselineRequests() {
        let sample = Self.sampleCompareBoard()
        let plan = DashboardQueryPlanner.compile(document: sample.doc, now: Self.now)

        guard case .executable(let metricExec) = plan.widgetPlan(at: sample.metricPos)?.state,
            case .metric(let primaryMetric) = metricExec.primaryRequest,
            case .metric(let baselineMetric) = metricExec.previousWindowRequest
        else {
            Issue.record("Expected executable metric timeseries with baseline")
            return
        }
        #expect(metricExec.comparisonOffset == Self.weekSeconds)
        #expect(metricExec.allowsBaselineDegradation)
        #expect(baselineMetric.window == primaryMetric.window.shiftedBack(by: Self.weekSeconds))
        #expect(baselineMetric.project == primaryMetric.project)
        #expect(baselineMetric.step == primaryMetric.step)
        #expect(baselineMetric.aggregations == primaryMetric.aggregations)
        #expect(baselineMetric.whereFilters == primaryMetric.whereFilters)
        #expect(baselineMetric.groupBy == primaryMetric.groupBy)
        #expect(baselineMetric.top == primaryMetric.top)

        guard case .executable(let logExec) = plan.widgetPlan(at: sample.logPos)?.state,
            case .log(let primaryLog) = logExec.primaryRequest,
            case .log(let baselineLog) = logExec.previousWindowRequest
        else {
            Issue.record("Expected executable log timeseries with baseline")
            return
        }
        #expect(logExec.comparisonOffset == 3_600)
        #expect(logExec.allowsBaselineDegradation)
        #expect(baselineLog.window == primaryLog.window.previousWindow)
        #expect(baselineLog.levels == primaryLog.levels)
        #expect(baselineLog.environment == primaryLog.environment)
    }

    @Test("Formula timeseries plans shifted baseline batch and variable changes update both windows")
    func plansShiftedFormulaBatchAndVariableRefresh() {
        let sample = Self.sampleCompareBoard()
        let plan = DashboardQueryPlanner.compile(document: sample.doc, now: Self.now)

        guard case .executable(let formulaExec) = plan.widgetPlan(at: sample.formulaPos)?.state,
            case .metricBatch(let primaryBatch) = formulaExec.primaryRequest,
            case .metricBatch(let baselineBatch) = formulaExec.previousWindowRequest
        else {
            Issue.record("Expected executable formula timeseries with baseline batch")
            return
        }
        #expect(formulaExec.comparisonOffset == Self.weekSeconds)
        #expect(formulaExec.allowsBaselineDegradation)
        #expect(formulaExec.formulaTarget?.baselineFormulaName == formulaExec.formulaTarget?.primaryFormulaName)
        #expect(baselineBatch.window == primaryBatch.window.shiftedBack(by: Self.weekSeconds))
        #expect(baselineBatch.step == primaryBatch.step)
        #expect(baselineBatch.queries == primaryBatch.queries)
        #expect(baselineBatch.formulas == primaryBatch.formulas)
        #expect(baselineBatch.formulas.allSatisfy { $0.compare == nil })

        let stagingPlan = DashboardQueryPlanner.compile(
            document: sample.doc,
            viewerState: DashboardViewerState(selectedVariables: ["env": "staging"]),
            now: Self.now
        )
        guard case .executable(let stagingExec) = stagingPlan.widgetPlan(at: sample.metricPos)?.state,
            case .metric(let stagingPrimary) = stagingExec.primaryRequest,
            case .metric(let stagingBaseline) = stagingExec.previousWindowRequest
        else {
            Issue.record("Expected executable staging metric timeseries")
            return
        }
        #expect(stagingPrimary.whereFilters == [DashboardCanonicalFilter(key: "env", value: "staging")])
        #expect(stagingBaseline.whereFilters == [DashboardCanonicalFilter(key: "env", value: "staging")])
    }

    @Test("Stat and timeseries sharing compare: previous_window deduplicate to one baseline request")
    func deduplicatesPreviousWindowBetweenStatAndTimeseries() {
        let statPos = DashboardPlannerTestFixtures.position(row: 0, widget: 0)
        let tsPos = DashboardPlannerTestFixtures.position(row: 0, widget: 1)
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            widgets: [
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    position: statPos,
                    metric: "http.latency",
                    aggregation: .p95,
                    step: "1m",
                    compare: .previousWindow
                ),
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .timeseries,
                    position: tsPos,
                    metric: "http.latency",
                    aggregation: .p95,
                    step: "1m",
                    compare: .previousWindow
                ),
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        #expect(plan.requests.count == 2)
        guard case .executable(let statExec) = plan.widgetPlan(at: statPos)?.state,
            case .executable(let tsExec) = plan.widgetPlan(at: tsPos)?.state
        else {
            Issue.record("Expected both stat and timeseries to be executable")
            return
        }
        #expect(statExec.primaryRequest == tsExec.primaryRequest)
        #expect(statExec.previousWindowRequest == tsExec.previousWindowRequest)
        #expect(!statExec.allowsBaselineDegradation)
        #expect(tsExec.allowsBaselineDegradation)
    }

    @Test("Compatible formula timeseries widgets coalesce both primary and shifted baseline batches")
    func coalescesFormulaTimeseriesPrimaryAndBaselineBatches() {
        let queries: [String: DashboardNamedQuery] = [
            "a": DashboardNamedQuery(metric: "m.a", aggregation: .sum, step: "1m"),
            "b": DashboardNamedQuery(metric: "m.b", aggregation: .sum, step: "1m"),
        ]
        let pos0 = DashboardPlannerTestFixtures.position(row: 0, widget: 0)
        let pos1 = DashboardPlannerTestFixtures.position(row: 0, widget: 1)
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            queries: queries,
            widgets: [
                DashboardWidget(position: pos0, kind: .known(.timeseries), formula: "a + b", compare: .offset("168h")),
                DashboardWidget(position: pos1, kind: .known(.timeseries), formula: "a - b", compare: .offset("168h")),
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        #expect(plan.requests.count == 2)

        guard case .executable(let exec0) = plan.widgetPlan(at: pos0)?.state,
            case .executable(let exec1) = plan.widgetPlan(at: pos1)?.state
        else {
            Issue.record("Expected both formula timeseries widgets to be executable")
            return
        }
        #expect(exec0.primaryRequest == exec1.primaryRequest)
        #expect(exec0.previousWindowRequest == exec1.previousWindowRequest)
        #expect(exec0.formulaTarget?.baselineFormulaName != nil)
        #expect(exec1.formulaTarget?.baselineFormulaName != nil)
        #expect(exec0.formulaTarget?.baselineFormulaName != exec1.formulaTarget?.baselineFormulaName)
    }

    @Test("Planner rejects invalid offsets, explicit offset on stat, and compare on unsupported widget types")
    func rejectsInvalidCompareConfigurations() {
        let pos0 = DashboardPlannerTestFixtures.position(row: 0, widget: 0)
        let pos1 = DashboardPlannerTestFixtures.position(row: 0, widget: 1)
        let pos2 = DashboardPlannerTestFixtures.position(row: 0, widget: 2)
        let pos3 = DashboardPlannerTestFixtures.position(row: 0, widget: 3)

        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            widgets: [
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .timeseries,
                    position: pos0,
                    metric: "cpu",
                    compare: .offset("7d")
                ),
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .stat,
                    position: pos1,
                    metric: "cpu",
                    compare: .offset("24h")
                ),
                DashboardPlannerTestFixtures.makeMetricWidget(
                    .bar,
                    position: pos2,
                    metric: "cpu",
                    compare: .previousWindow
                ),
                DashboardWidget(
                    position: pos3,
                    kind: .known(.note),
                    compare: .previousWindow,
                    markdown: "Runbook"
                ),
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        #expect(plan.widgetPlan(at: pos0)?.state == .failed(.invalidDuration(field: "compare", rawValue: "7d")))
        if case .failed(.invalidWidgetConfiguration) = plan.widgetPlan(at: pos1)?.state {
        } else {
            Issue.record("Expected invalidWidgetConfiguration for stat with explicit offset")
        }
        if case .failed(.invalidWidgetConfiguration) = plan.widgetPlan(at: pos2)?.state {
        } else {
            Issue.record("Expected invalidWidgetConfiguration for bar with compare")
        }
        if case .failed(.invalidWidgetConfiguration) = plan.widgetPlan(at: pos3)?.state {
        } else {
            Issue.record("Expected invalidWidgetConfiguration for note with compare")
        }
    }
}
