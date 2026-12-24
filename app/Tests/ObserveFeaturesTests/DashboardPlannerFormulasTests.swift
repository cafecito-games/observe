// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Planner — Formula Compilation, Coalescing & Isolation (#323)")
struct DashboardPlannerFormulasTests {
    private static let now = DashboardPlannerTestFixtures.referenceNow

    @Test("Compiles all six formula-capable metric widget types into canonical batch requests")
    func compilesAllSixFormulaWidgetTypes() throws {
        let widgets = Self.makeAllSixFormulaWidgets()
        let document = Self.makeAllSixFormulaDocument(widgets: widgets)
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.now)
        #expect(plan.requests.count == 1)

        guard case .metricBatch(let batch) = plan.requests.first else {
            Issue.record("Expected single coalesced .metricBatch request, got \(plan.requests)")
            return
        }
        try verifyCompiledLeaves(in: batch)
        try verifyCompiledSixWidgetTargets(widgets: widgets, batch: batch, plan: plan)
        #expect(plan.dependentsByRequest[.metricBatch(batch)]?.count == 6)
    }

    @Test("Deduplicates identical formula widgets and separates conflicting overrides or windows")
    func coalescingAndSplittingRules() throws {
        let queries: [String: DashboardNamedQuery] = [
            "a": DashboardNamedQuery(metric: "cpu.used", aggregation: .sum),
            "b": DashboardNamedQuery(metric: "cpu.total", aggregation: .sum),
        ]
        let identical1 = Self.makeFormulaWidget(.timeseries, index: 0, formula: "a / b")
        let identical2 = Self.makeFormulaWidget(.timeseries, index: 1, formula: "a / b")
        let prodOverride = Self.makeFormulaWidget(
            .timeseries,
            index: 2,
            formula: "a / b",
            whereFilters: ["env": "prod"]
        )
        let shortRange = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 3),
            kind: .known(.timeseries),
            range: "15m",
            formula: "a / b"
        )
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            queries: queries,
            widgets: [identical1, identical2, prodOverride, shortRange]
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        #expect(plan.requests.count == 3)

        let exec1 = try #require(execution(for: identical1.position, in: plan))
        let exec2 = try #require(execution(for: identical2.position, in: plan))
        #expect(exec1.primaryRequest == exec2.primaryRequest)
        #expect(exec1.formulaTarget?.primaryFormulaName == exec2.formulaTarget?.primaryFormulaName)
        if case .metricBatch(let batch) = exec1.primaryRequest {
            #expect(batch.formulas.count == 1)
        } else {
            Issue.record("Expected .metricBatch request")
        }

        let execProd = try #require(execution(for: prodOverride.position, in: plan))
        let execShort = try #require(execution(for: shortRange.position, in: plan))
        #expect(execProd.primaryRequest != exec1.primaryRequest)
        #expect(execShort.primaryRequest != exec1.primaryRequest)
        #expect(execShort.primaryRequest != execProd.primaryRequest)
    }

    @Test("Splits coalesced batches cleanly when combined formula count exceeds 64")
    func splitsBatchesAtMaxFormulasCap() {
        let queries = ["a": DashboardNamedQuery(metric: "api.a", aggregation: .sum)]
        let widgets: [DashboardWidget] = (0..<70).map { index in
            Self.makeFormulaWidget(.timeseries, index: index, formula: "a + \(index + 1)")
        }
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h",
            queries: queries,
            widgets: widgets
        )

        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        #expect(plan.requests.count == 2)
        for request in plan.requests {
            guard case .metricBatch(let batch) = request else {
                Issue.record("Expected .metricBatch request")
                return
            }
            #expect(batch.formulas.count <= BatchMetricsRequest.maxFormulas)
            #expect(batch.queries.count <= BatchMetricsRequest.maxQueries)
        }
    }

    @Test("Broken formula widgets fail closed individually without failing healthy formula siblings")
    func brokenFormulaWidgetsIsolatedFromHealthySiblings() {
        let healthy = Self.makeFormulaWidget(.stat, index: 1, formula: "ok_a / ok_b")
        for (label, broken) in Self.makeBrokenFormulaCases() {
            let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
                range: "1h",
                queries: Self.isolationQueries,
                formulas: Self.isolationFormulas,
                widgets: [broken, healthy]
            )
            let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
            let state = plan.widgetPlan(at: broken.position)?.state
            if case .failed = state {
                // Expected fail-closed planning error for broken widget.
            } else {
                Issue.record("Expected .failed for '\(label)', got \(String(describing: state))")
            }
            #expect(execution(for: healthy.position, in: plan) != nil, "Healthy sibling failed: \(label)")
            #expect(plan.requests.count == 1, "Expected 1 batch request for healthy sibling: \(label)")
        }
    }

    @Test("Stacked-area formula omitting widget agg sends resolved additive agg on wire for top-N ranking")
    func stackedAreaOmittedAggEmitsResolvedAdditiveWireAgg() throws {
        let queries: [String: DashboardNamedQuery] = [
            "sum_a": DashboardNamedQuery(metric: "api.a", groupBy: ["service"], aggregation: .sum),
            "sum_b": DashboardNamedQuery(metric: "api.b", groupBy: ["service"], aggregation: .sum),
            "rate_a": DashboardNamedQuery(metric: "api.r", groupBy: ["service"], aggregation: .rate),
            "logs_a": DashboardNamedQuery(source: .logs, levels: [.error]),
        ]
        let sumStack = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.stackedArea), formula: "sum_a + sum_b", top: 2
        )
        let rateStack = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.stackedArea), formula: "rate_a * 2", top: 2
        )
        let logStack = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 2),
            kind: .known(.stackedArea), formula: "logs_a * 1", top: 2
        )
        let doc = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            range: "1h", queries: queries, widgets: [sumStack, rateStack, logStack]
        )
        let plan = DashboardQueryPlanner.compile(document: doc, now: Self.now)
        guard case .metricBatch(let batch) = plan.requests.first else {
            Issue.record("Expected coalesced .metricBatch request")
            return
        }
        let sumName = execution(for: sumStack.position, in: plan)?.formulaTarget?.primaryFormulaName
        let rateName = execution(for: rateStack.position, in: plan)?.formulaTarget?.primaryFormulaName
        let logName = execution(for: logStack.position, in: plan)?.formulaTarget?.primaryFormulaName
        let sumFormula = try #require(batch.formulas.first { $0.name == sumName })
        let rateFormula = try #require(batch.formulas.first { $0.name == rateName })
        let logFormula = try #require(batch.formulas.first { $0.name == logName })
        #expect(sumFormula.aggregation == .sum && sumFormula.top == 2)
        #expect(rateFormula.aggregation == .rate && rateFormula.top == 2)
        #expect(logFormula.aggregation == .count && logFormula.top == 2)
    }
}

extension DashboardPlannerFormulasTests {
    private static let isolationQueries: [String: DashboardNamedQuery] = [
        "ok_a": DashboardNamedQuery(metric: "api.a", groupBy: ["service"], aggregation: .sum),
        "ok_b": DashboardNamedQuery(metric: "api.b", groupBy: ["service"], aggregation: .sum),
        "diff_group": DashboardNamedQuery(metric: "api.c", groupBy: ["region"], aggregation: .sum),
        "diff_range": DashboardNamedQuery(metric: "api.d", aggregation: .sum, range: "15m"),
        "diff_step": DashboardNamedQuery(metric: "api.e", aggregation: .sum, step: "5m"),
        "with_top": DashboardNamedQuery(metric: "api.f", top: 5, aggregation: .sum),
        "p99_leaf": DashboardNamedQuery(metric: "api.g", aggregation: .p99),
    ]

    private static let isolationFormulas: [String: String] = [
        "cycle_a": "cycle_b + 1",
        "cycle_b": "cycle_a + 1",
        "broken_named": "ok_a + ghost",
    ]

    private static func makeAllSixFormulaWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 0),
                kind: .known(.stat),
                title: "Error %",
                formula: "error_pct",
                aggregation: .avg,
                aggregationOrder: .after,
                unit: "%",
                compare: .previousWindow,
                sparkline: true
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 1),
                kind: .known(.meter),
                title: "Budget",
                formula: "error_pct",
                aggregation: .max,
                aggregationOrder: .before,
                of: 5.0
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 2),
                kind: .known(.timeseries),
                title: "Trend",
                formula: "error_pct",
                top: 5
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 3),
                kind: .known(.stackedArea),
                title: "Stacked",
                formula: "requests + errors",
                aggregation: .sum
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 4),
                kind: .known(.bar),
                title: "Top routes",
                formula: "error_pct",
                top: 3
            ),
            DashboardWidget(
                position: DashboardPlannerTestFixtures.position(widget: 5),
                kind: .known(.heatmap),
                title: "Route heat",
                formula: "error_ratio"
            ),
        ]
    }

    private static func makeAllSixFormulaDocument(widgets: [DashboardWidget]) -> DashboardDocument {
        let queries: [String: DashboardNamedQuery] = [
            "errors": DashboardNamedQuery(
                source: .logs,
                search: "timeout $env",
                levels: [.error, .fatal],
                whereFilters: ["service": "$service"]
            ),
            "requests": DashboardNamedQuery(
                metric: "api.requests",
                whereFilters: ["service": "$service"],
                groupBy: ["route"],
                aggregation: .sum
            ),
        ]
        return DashboardPlannerTestFixtures.makeSingleSectionDocument(
            project: "checkout",
            range: "1h",
            variables: [
                DashboardVariable(name: "service", values: ["api"], defaultValue: "api"),
                DashboardVariable(name: "env", values: ["prod"], defaultValue: "prod"),
            ],
            queries: queries,
            formulas: ["error_ratio": "errors / requests", "error_pct": "error_ratio * 100"],
            widgets: widgets
        )
    }

    private func verifyCompiledLeaves(in batch: CanonicalMetricBatchRequest) throws {
        #expect(batch.queries.map(\.name) == ["errors", "requests"])
        #expect(batch.step == 60)

        let logLeaf = try #require(batch.queries.first { $0.name == "errors" })
        #expect(logLeaf.source == .logs)
        #expect(logLeaf.project == "checkout")
        #expect(logLeaf.search == "timeout prod")
        #expect(logLeaf.levels == [.error, .fatal])
        #expect(logLeaf.whereFilters == [DashboardCanonicalFilter(key: "service", value: "api")])

        let metricLeaf = try #require(batch.queries.first { $0.name == "requests" })
        #expect(metricLeaf.source == .metrics)
        #expect(metricLeaf.metric == "api.requests")
        #expect(metricLeaf.groupBy == ["route"])
        #expect(metricLeaf.aggregation == .sum)
    }

    private func verifyCompiledSixWidgetTargets(
        widgets: [DashboardWidget],
        batch: CanonicalMetricBatchRequest,
        plan: DashboardQueryPlan
    ) throws {
        let statTarget = try #require(execution(for: widgets[0].position, in: plan)?.formulaTarget)
        #expect(statTarget.sparklineFormulaName != nil)
        #expect(statTarget.groupedDimensions == ["route"])

        let statPrimary = try #require(batch.formulas.first { $0.name == statTarget.primaryFormulaName })
        #expect(statPrimary.output == .scalar)
        #expect(statPrimary.aggregation == .avg)
        #expect(statPrimary.aggregationOrder == .after)
        #expect(statPrimary.compare == .previousWindow)

        let statSparkline = try #require(batch.formulas.first { $0.name == statTarget.sparklineFormulaName })
        #expect(statSparkline.output == .series)
        #expect(statSparkline.compare == nil)

        let heatmapTarget = try #require(execution(for: widgets[5].position, in: plan)?.formulaTarget)
        #expect(heatmapTarget.primaryFormulaName == "error_ratio")
        let helperFormula = try #require(batch.formulas.first { $0.name == "error_ratio" })
        #expect(helperFormula.expression == "errors / requests")
        #expect(helperFormula.output == .series)

        let barExec = try #require(execution(for: widgets[4].position, in: plan))
        let barFormula = try #require(
            batch.formulas.first { $0.name == barExec.formulaTarget?.primaryFormulaName }
        )
        #expect(barFormula.output == .scalar && barFormula.top == 3)

        let stackedExec = try #require(execution(for: widgets[3].position, in: plan))
        let stackedFormula = try #require(
            batch.formulas.first { $0.name == stackedExec.formulaTarget?.primaryFormulaName }
        )
        #expect(stackedFormula.output == .series)
    }

    private static func makeBrokenFormulaCases() -> [(String, DashboardWidget)] {
        [
            ("syntax error", makeFormulaWidget(.stat, formula: "ok_a /")),
            ("undeclared reference", makeFormulaWidget(.stat, formula: "ok_a + missing_query")),
            ("reserved identifier", makeFormulaWidget(.stat, formula: "sum + ok_a")),
            ("constant only", makeFormulaWidget(.stat, formula: "42 * 2")),
            ("cyclic named formula", makeFormulaWidget(.stat, formula: "cycle_a")),
            ("broken transitive named formula", makeFormulaWidget(.stat, formula: "broken_named * 2")),
            ("mismatched grouping", makeFormulaWidget(.timeseries, formula: "ok_a + diff_group")),
            ("mismatched window", makeFormulaWidget(.timeseries, formula: "ok_a + diff_range")),
            ("mismatched step", makeFormulaWidget(.timeseries, formula: "ok_a + diff_step")),
            ("sub-second step", makeFormulaWidget(.timeseries, formula: "ok_a + ok_b", step: "500ms")),
            ("leaf with top", makeFormulaWidget(.timeseries, formula: "ok_a + with_top")),
            ("non-additive stacked_area leaf", makeFormulaWidget(.stackedArea, formula: "p99_leaf * 2")),
            (
                "non-additive stacked_area widget agg",
                makeFormulaWidget(.stackedArea, formula: "ok_a + ok_b", aggregation: .avg)
            ),
            (
                "group_by on formula widget",
                makeFormulaWidget(.timeseries, formula: "ok_a + ok_b", groupBy: ["service"])
            ),
            (
                "undeclared variable in widget where",
                makeFormulaWidget(.stat, formula: "ok_a / ok_b", whereFilters: ["env": "$nope"])
            ),
        ]
    }

    private static func makeFormulaWidget(
        _ type: DashboardWidgetType,
        index: Int = 0,
        formula: String,
        step: String? = nil,
        groupBy: [String] = [],
        aggregation: MetricAggregation? = nil,
        whereFilters: [String: String] = [:]
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: index),
            kind: .known(type),
            formula: formula,
            whereFilters: whereFilters,
            groupBy: groupBy,
            aggregation: aggregation,
            step: step
        )
    }

    private func execution(
        for position: DashboardWidgetPosition,
        in plan: DashboardQueryPlan
    ) -> DashboardWidgetExecution? {
        guard case .executable(let execution) = plan.widgetPlan(at: position)?.state else {
            return nil
        }
        return execution
    }
}
