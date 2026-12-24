// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Table Outer-Join, Numeric Sort, Sparklines & Drill-Down")
struct DashboardTablePresentationTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_770_000_000)
    private static let window = DashboardAbsoluteWindow(
        from: baseNow.addingTimeInterval(-3600),
        to: baseNow
    )

    @Test(
        "Outer-joins shuffled (service, region) tuples, preserves missing vs 0, sorts numerically, and caps post-sort")
    func outerJoinNumericSortMissingAndPostSortLimit() throws {
        let data = Self.makeMultiRowSampleData()
        let outcome = Self.buildPresentation(data: data)
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }

        // 4 total rows capped post-sort to 3: 10 > 2 (alpha-tie) > 2 (billing); zero-svc (0) truncated.
        #expect(model.totalRowCount == 4)
        #expect(model.rows.count == 3)
        #expect(model.truncationSummary == "Showing 3 of 4 rows")
        #expect(model.rows.map(\.primaryLabel) == ["checkout", "alpha-tie", "billing"])

        let checkoutRow = model.rows[0]
        if case .numeric(let value, _, _, let segments) = checkoutRow.cells[0].value {
            #expect(value == 10 && segments.count == 1 && segments[0].points.count == 2)
        } else {
            Issue.record("Expected numeric RPS cell with sparkline")
        }
        #expect(checkoutRow.cells[1].value == .missing && checkoutRow.cells[1].value.displayText == "—")
        #expect(model.severity == .critical)

        // Ascending sort on p99 keeps numeric 0 and 550 above missing cells.
        let ascOutcome = Self.buildPresentation(
            data: data,
            sortOverride: TableSortState(key: .column("p99"), direction: .asc)
        )
        guard case .loaded(let ascModel) = ascOutcome else {
            Issue.record("Expected loaded asc presentation")
            return
        }
        #expect(ascModel.rows.map(\.primaryLabel) == ["zero-svc", "billing", "alpha-tie"])
        if case .numeric(let zeroVal, _, _, _) = ascModel.rows[0].cells[1].value {
            #expect(zeroVal == 0)
        } else {
            Issue.record("Expected explicit numeric 0 distinct from missing")
        }
        #expect(ascModel.rows[2].cells[1].value == .missing)
    }

    @Test("Fails closed per column on mismatched runtime keys without hiding healthy sibling columns")
    func runtimeKeyValidationFailsClosedPerColumn() {
        let data = Self.makeMismatchedKeyData()
        let outcome = Self.buildPresentation(data: data)
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation with partial dataError column")
            return
        }
        #expect(model.columns[0].status == .loaded)
        #expect(model.columns[1].status.isError)
        #expect(model.partialFailureSummary != nil)
        if case .columnError = model.rows[0].cells[1].value {
            #expect(model.rows[0].cells[1].value.displayText == "Error")
        } else {
            Issue.record("Expected columnError cell, got \(model.rows[0].cells[1].value)")
        }
    }

    @Test("Drill-down builds exact MetricScope with all row dimensions and fails closed on empty dimension value")
    func drillDownPreservesAllDimensionsAndFailsClosedOnEmptyValue() throws {
        let data = Self.makeDrillDownSampleData()
        let outcome = Self.buildPresentation(data: data)
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation")
            return
        }

        let healthyRow = model.rows[0]
        let scope = try #require(healthyRow.cells[0].drillDownScope)
        #expect(scope.project == "checkout-api")
        #expect(scope.metricName == "http.requests")
        #expect(scope.timeRange == Self.window.timeRange)
        #expect(scope.aggregations == [.rate])
        #expect(scope.stepOverride == 60)
        #expect(scope.groupBy.isEmpty && scope.topK == nil)
        #expect(scope.whereFilters == ["env": "prod", "service": "checkout", "region": "us-east"])
        #expect(healthyRow.rowDrillDownScope == scope)

        let emptyDimRow = model.rows[1]
        #expect(emptyDimRow.rowDrillDownScope == nil)
        #expect(emptyDimRow.cells[0].drillDownScope == nil)
    }

    @Test("Marks duplicate runtime keys as dataError")
    func duplicateRuntimeKeysProduceDataError() {
        let rpsColumn = DashboardTableColumnExecution(
            id: "rps", label: "RPS", requestKey: .metric(Self.makeMetricRequest(name: "http.requests", agg: .rate)),
            effectiveAggregation: .rate
        )
        let dupPlan = DashboardTableExecutionPlan(
            groupDimensions: ["service"], columns: [rpsColumn], defaultSortColumnID: "rps",
            defaultSortDirection: .desc, rowLimit: 50
        )
        let dupResult = MetricQueryResult(
            name: "http.requests", from: Self.window.from, to: Self.window.to, step: 60,
            series: [
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "api"], points: [],
                    summary: ["rate": 10]),
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "api"], points: [],
                    summary: ["rate": 12]),
            ]
        )
        let dupOutcome = Self.buildPresentation(
            data: .metricTable(
                plan: dupPlan, columns: [DashboardTableColumnData(column: rpsColumn, payload: .metric(dupResult))])
        )
        if case .dataError = dupOutcome {
            // Expected duplicate key rejection when all columns fail validation.
        } else {
            Issue.record("Expected dataError outcome for duplicate runtime key, got \(String(describing: dupOutcome))")
        }
    }

    @Test("Isolates partial formula server-support errors and falls back row drill-down to first metric column")
    func partialFormulaServerSupportAndRowDrillDownFallback() {
        let rpsColumn = DashboardTableColumnExecution(
            id: "rps", label: "RPS", requestKey: .metric(Self.makeMetricRequest(name: "http.requests", agg: .rate)),
            effectiveAggregation: .rate
        )
        let formulaBatch = CanonicalMetricBatchRequest(window: Self.window, step: 60, queries: [], formulas: [])
        let formulaColumn = DashboardTableColumnExecution(
            id: "err", label: "Error %", requestKey: .metricBatch(formulaBatch), effectiveAggregation: .avg
        )
        let mixedPlan = DashboardTableExecutionPlan(
            groupDimensions: ["service"], columns: [rpsColumn, formulaColumn], defaultSortColumnID: "err",
            defaultSortDirection: .desc, rowLimit: 50
        )
        let singleSeriesResult = MetricQueryResult(
            name: "http.requests", from: Self.window.from, to: Self.window.to, step: 60,
            series: [
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "api"], points: [],
                    summary: ["rate": 10])
            ]
        )
        let mixedOutcome = Self.buildPresentation(
            data: .metricTable(
                plan: mixedPlan,
                columns: [
                    DashboardTableColumnData(column: rpsColumn, payload: .metric(singleSeriesResult)),
                    DashboardTableColumnData(column: formulaColumn, payload: .serverSupportRequired(.formula)),
                ]
            )
        )
        guard case .loaded(let presentation) = mixedOutcome else {
            Issue.record("Expected loaded mixed presentation, got \(String(describing: mixedOutcome))")
            return
        }
        #expect(presentation.columns[1].status == .serverSupportRequired(.formula))
        #expect(presentation.rows.first?.rowDrillDownScope?.metricName == "http.requests")
    }
}

extension DashboardTablePresentationTests {
    private static func makeMetricRequest(
        name: String,
        agg: MetricAggregation,
        whereFilters: [DashboardCanonicalFilter] = []
    ) -> CanonicalMetricRequest {
        CanonicalMetricRequest(
            project: "checkout-api",
            name: name,
            window: window,
            step: 60,
            aggregations: [agg],
            whereFilters: whereFilters,
            groupBy: ["region", "service"],
            top: nil
        )
    }

    private static func makeMultiRowSampleData() -> DashboardWidgetData {
        let rpsCol = DashboardTableColumnExecution(
            id: "rps",
            label: "RPS",
            requestKey: .metric(makeMetricRequest(name: "http.requests", agg: .rate)),
            effectiveAggregation: .rate,
            explicitStep: 60,
            unit: "req/s",
            sparkline: true
        )
        let p99Col = DashboardTableColumnExecution(
            id: "p99",
            label: "p99",
            requestKey: .metric(makeMetricRequest(name: "http.duration", agg: .p99)),
            effectiveAggregation: .p99,
            unit: "ms",
            colourBy: DashboardColourThresholds(warnAbove: 200, criticalAbove: 500)
        )
        let plan = DashboardTableExecutionPlan(
            groupDimensions: ["service", "region"],
            columns: [rpsCol, p99Col],
            defaultSortColumnID: "rps",
            defaultSortDirection: .desc,
            rowLimit: 3
        )
        return .metricTable(
            plan: plan,
            columns: [
                DashboardTableColumnData(column: rpsCol, payload: .metric(makeSampleRPSResult())),
                DashboardTableColumnData(column: p99Col, payload: .metric(makeSampleP99Result())),
            ]
        )
    }

    private static func makeSampleRPSResult() -> MetricQueryResult {
        MetricQueryResult(
            name: "http.requests",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.requests",
                    type: .counter,
                    labels: ["service": "checkout", "region": "us-east"],
                    points: [
                        MetricPoint(timestamp: baseNow.addingTimeInterval(-120), values: ["rate": 8], count: 1),
                        MetricPoint(timestamp: baseNow.addingTimeInterval(-60), values: ["rate": 10], count: 1),
                    ],
                    summary: ["rate": 10]
                ),
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "billing", "region": "eu-west"],
                    points: [], summary: ["rate": 2]),
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "zero-svc", "region": "us-west"],
                    points: [], summary: ["rate": 0]),
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "alpha-tie", "region": "us-east"],
                    points: [], summary: ["rate": 2]),
            ]
        )
    }

    private static func makeSampleP99Result() -> MetricQueryResult {
        MetricQueryResult(
            name: "http.duration",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.duration", type: .distribution, labels: ["region": "eu-west", "service": "billing"],
                    points: [], summary: ["p99": 550]),
                MetricSeries(
                    name: "http.duration", type: .distribution, labels: ["region": "us-west", "service": "zero-svc"],
                    points: [], summary: ["p99": 0]),
            ]
        )
    }

    private static func makeMismatchedKeyData() -> DashboardWidgetData {
        let rpsCol = DashboardTableColumnExecution(
            id: "rps", label: "RPS", requestKey: .metric(makeMetricRequest(name: "http.requests", agg: .rate)),
            effectiveAggregation: .rate
        )
        let badCol = DashboardTableColumnExecution(
            id: "p99", label: "p99", requestKey: .metric(makeMetricRequest(name: "http.duration", agg: .p99)),
            effectiveAggregation: .p99
        )
        let plan = DashboardTableExecutionPlan(
            groupDimensions: ["service", "region"],
            columns: [rpsCol, badCol],
            defaultSortColumnID: "rps",
            defaultSortDirection: .desc,
            rowLimit: 50
        )
        let goodResult = MetricQueryResult(
            name: "http.requests",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "api", "region": "us-east"], points: [],
                    summary: ["rate": 12])
            ]
        )
        let badResult = MetricQueryResult(
            name: "http.duration",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.duration", type: .distribution, labels: ["service": "api"], points: [],
                    summary: ["p99": 99])
            ]
        )
        return .metricTable(
            plan: plan,
            columns: [
                DashboardTableColumnData(column: rpsCol, payload: .metric(goodResult)),
                DashboardTableColumnData(column: badCol, payload: .metric(badResult)),
            ]
        )
    }

    private static func makeDrillDownSampleData() -> DashboardWidgetData {
        let req = makeMetricRequest(
            name: "http.requests",
            agg: .rate,
            whereFilters: [DashboardCanonicalFilter(key: "env", value: "prod")]
        )
        let rpsCol = DashboardTableColumnExecution(
            id: "rps", label: "RPS", requestKey: .metric(req), effectiveAggregation: .rate, explicitStep: 60
        )
        let plan = DashboardTableExecutionPlan(
            groupDimensions: ["service", "region"],
            columns: [rpsCol],
            defaultSortColumnID: "rps",
            defaultSortDirection: .desc,
            rowLimit: 50
        )
        let result = MetricQueryResult(
            name: "http.requests",
            from: window.from,
            to: window.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "checkout", "region": "us-east"],
                    points: [], summary: ["rate": 50]),
                MetricSeries(
                    name: "http.requests", type: .counter, labels: ["service": "broken", "region": "   "],
                    points: [], summary: ["rate": 10]),
            ]
        )
        return .metricTable(
            plan: plan,
            columns: [DashboardTableColumnData(column: rpsCol, payload: .metric(result))]
        )
    }

    private static func buildPresentation(
        data: DashboardWidgetData,
        sortOverride: TableSortState? = nil
    ) -> MetricWidgetOutcome<TableWidgetPresentation> {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.table),
            title: "Services"
        )
        let doc = DashboardDocument(
            dashboard: "test",
            title: "Test",
            sections: [DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .tall, widgets: [widget])])]
        )
        return TableWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: data,
            resolvedWindow: window,
            sortOverride: sortOverride
        )
    }
}
