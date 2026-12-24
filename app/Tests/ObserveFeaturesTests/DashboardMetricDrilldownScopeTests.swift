// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Metric Widget Drill-Down Scope")
struct DashboardMetricDrilldownScopeTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Named query and widget predicates, variables, project, group_by, top, step, and range propagate on tap")
    @MainActor
    func namedQueryAndVariablePredicatesPropagateOnTap() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.timeseries),
            range: "24h",
            query: "checkout_latency",
            whereFilters: ["region": "us-east", "service": "checkout-worker"],
            step: "5m"
        )
        let namedQuery = DashboardNamedQuery(
            project: "$project",
            metric: "api.latency_ms",
            whereFilters: ["env": "$env", "service": "checkout-api"],
            groupBy: ["route", "status"],
            top: 10,
            aggregation: .p99
        )
        let document = Self.makeDocument(
            variables: [
                DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod"),
                DashboardVariable(name: "project", values: ["core", "payments"], defaultValue: "core"),
            ],
            queries: ["checkout_latency": namedQuery],
            widgets: [widget]
        )
        let viewerState = DashboardViewerState(
            rangeOverride: .last6Hours,
            selectedVariables: ["env": "staging", "project": "payments"]
        )
        let plan = DashboardQueryPlanner.compile(document: document, viewerState: viewerState, now: Self.baseNow)
        let captured = try captureDrilldownScope(
            widget: widget,
            document: document,
            plan: plan,
            data: .metric(primary: Self.makeMetricResult(name: "api.latency_ms"), previousWindow: nil),
            effectiveTimeRange: .last6Hours
        )
        let expected = MetricScope(
            project: "payments",
            metricName: "api.latency_ms",
            timeRange: .last24Hours,
            aggregations: [.p99],
            groupBy: ["route", "status"],
            whereFilters: ["env": "staging", "region": "us-east", "service": "checkout-worker"],
            topK: 10,
            stepOverride: 300
        )
        #expect(captured == expected)
    }

    @Test("Quantile band preserves all percentile aggregations and omits stepOverride when step is auto")
    @MainActor
    func quantileBandPreservesAggregationsAndAutoStep() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.quantileBand),
            metric: "api.latency_ms",
            whereFilters: ["env": "prod"],
            groupBy: ["service"],
            aggregations: [.p50, .p95, .p99]
        )
        let document = Self.makeDocument(project: "edge", widgets: [widget])
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let captured = try captureDrilldownScope(
            widget: widget,
            document: document,
            plan: plan,
            data: .metric(primary: Self.makeMetricResult(name: "api.latency_ms"), previousWindow: nil),
            effectiveTimeRange: .last1Hour
        )
        let expected = MetricScope(
            project: "edge",
            metricName: "api.latency_ms",
            timeRange: .last1Hour,
            aggregations: [.p50, .p95, .p99],
            groupBy: ["service"],
            whereFilters: ["env": "prod"]
        )
        #expect(captured == expected)
    }

    @Test("Histogram widget preserves predicates, project, group_by, top, and range override on tap")
    @MainActor
    func histogramWidgetPreservesPredicatesOnTap() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.histogram),
            range: "6h",
            metric: "api.latency_ms",
            whereFilters: ["env": "$env", "route": "/checkout"],
            groupBy: ["region"],
            top: 3
        )
        let document = Self.makeDocument(
            project: "checkout",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            widgets: [widget]
        )
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let captured = try captureDrilldownScope(
            widget: widget,
            document: document,
            plan: plan,
            data: .metricDistribution(Self.makeDistributionResult(name: "api.latency_ms")),
            effectiveTimeRange: .last1Hour
        )
        let expected = MetricScope(
            project: "checkout",
            metricName: "api.latency_ms",
            timeRange: .last6Hours,
            groupBy: ["region"],
            whereFilters: ["env": "prod", "route": "/checkout"],
            topK: 3
        )
        #expect(captured == expected)
    }

    @Test("Empty metric widget still drills down with predicates intact")
    @MainActor
    func emptyMetricWidgetDrillsDownWithPredicates() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.stat),
            metric: "api.latency_ms",
            whereFilters: ["service": "canary"],
            aggregation: .p99
        )
        let document = Self.makeDocument(widgets: [widget])
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let emptyResult = MetricQueryResult(
            name: "api.latency_ms",
            from: Self.baseNow.addingTimeInterval(-3_600),
            to: Self.baseNow,
            step: 60,
            series: []
        )
        let captured = try captureDrilldownScope(
            widget: widget,
            document: document,
            plan: plan,
            data: .metric(primary: emptyResult, previousWindow: nil),
            effectiveTimeRange: .last1Hour
        )
        #expect(captured?.metricName == "api.latency_ms")
        #expect(captured?.whereFilters == ["service": "canary"])
        #expect(captured?.aggregations == [.p99])
    }

    @Test("Log-backed and formula widgets do not emit a metric explorer drill-down")
    @MainActor
    func nonMetricSourcesDoNotDrillDownToMetrics() throws {
        let logStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.stat),
            source: .logs,
            whereFilters: ["service": "canary"],
            levels: [.error]
        )
        let formulaStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 1, widgetIndex: 0),
            kind: .known(.stat),
            formula: "errors / total"
        )
        let document = Self.makeDocument(
            queries: [
                "errors": DashboardNamedQuery(metric: "http.errors", aggregation: .sum),
                "total": DashboardNamedQuery(metric: "http.requests", aggregation: .sum),
            ],
            widgets: [logStat, formulaStat]
        )
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let emptyLogs = LogPage(logs: [], nextCursor: nil, hasMore: false)
        let logScope = try captureDrilldownScope(
            widget: logStat,
            document: document,
            plan: plan,
            data: .log(primary: emptyLogs, previousWindow: nil, bucketStep: 60),
            effectiveTimeRange: .last1Hour
        )
        let formulaScope = try captureDrilldownScope(
            widget: formulaStat,
            document: document,
            plan: plan,
            data: .formula(Self.makeFormulaData()),
            effectiveTimeRange: .last1Hour
        )
        #expect(logScope == nil)
        #expect(formulaScope == nil)
    }
}

extension DashboardMetricDrilldownScopeTests {
    @Test("Fallback drill-down without a compiled widgetPlan preserves merged predicates")
    @MainActor
    func fallbackDrilldownWithoutPlanPreservesPredicates() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.bar),
            query: "route_latency",
            whereFilters: ["region": "eu-west"]
        )
        let document = Self.makeDocument(
            project: "core",
            queries: [
                "route_latency": DashboardNamedQuery(
                    metric: "api.latency_ms",
                    whereFilters: ["env": "prod"],
                    groupBy: ["route"],
                    top: 5,
                    aggregation: .p95,
                    step: "1m"
                )
            ],
            widgets: [widget]
        )
        let captured = try captureDrilldownScope(
            widget: widget,
            document: document,
            plan: nil,
            data: .metric(primary: Self.makeMetricResult(name: "api.latency_ms"), previousWindow: nil),
            effectiveTimeRange: .last6Hours
        )
        let expected = MetricScope(
            project: "core",
            metricName: "api.latency_ms",
            timeRange: .last6Hours,
            aggregations: [.p95],
            groupBy: ["route"],
            whereFilters: ["env": "prod", "region": "eu-west"],
            topK: 5,
            stepOverride: 60
        )
        #expect(captured == expected)
    }

    @Test("MetricQueryStore initialized from MetricScope retains predicates through discovery and execution")
    @MainActor
    func metricQueryStoreRetainsPredicatesFromScope() async {
        let scope = MetricScope(
            project: "payments",
            metricName: "api.latency_ms",
            timeRange: .last6Hours,
            aggregations: [.p99, .p50],
            groupBy: ["route"],
            whereFilters: ["env": "staging", "service": "checkout-api"],
            topK: 5,
            stepOverride: 300
        )
        let metricInfo = MetricNameInfo(
            projectID: "payments",
            name: "api.latency_ms",
            type: .distribution,
            unit: "ms",
            seriesCount: 4,
            attributes: ["env": ["prod", "staging"], "service": ["checkout-api"], "route": ["/checkout"]]
        )
        let fakeService = FakeMetricService(
            metricNamesResponse: .success([metricInfo]),
            metricQueryResponse: .success(Self.makeMetricResult(name: "api.latency_ms"))
        )
        let store = MetricQueryStore(
            metricService: fakeService,
            initialQuery: scope.toExplorerQuery(),
            now: { Self.baseNow }
        )

        await store.loadIfNeeded()

        #expect(store.query == scope.toExplorerQuery())
        let executed = fakeService.recordedMetricQueries.last
        #expect(executed == scope.toExplorerQuery().toMetricQuery(for: .distribution))
    }

    @MainActor
    private func captureDrilldownScope(
        widget: DashboardWidget,
        document: DashboardDocument,
        plan: DashboardQueryPlan?,
        data: DashboardWidgetData,
        effectiveTimeRange: TimeRange
    ) throws -> MetricScope? {
        let registry = DashboardWidgetRendererRegistry.metricWidgets()
        let registration = try #require(registry.registration(for: widget.kind))
        var captured: MetricScope?
        let renderContext = DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .medium,
            columnSpan: 6,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan?.widgetPlan(at: widget.position),
            data: data,
            isRefreshing: false,
            lastSucceededAt: Self.baseNow,
            effectiveTimeRange: effectiveTimeRange,
            resolvedWindow: plan?.resolvedBoardWindow,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openMetricsQuery: { captured = $0 }),
            now: { Self.baseNow }
        )
        let chrome = registration.chrome?(renderContext)
        chrome?.onTap?()
        return captured
    }

    private static func makeDocument(
        project: String? = nil,
        variables: [DashboardVariable] = [],
        queries: [String: DashboardNamedQuery] = [:],
        widgets: [DashboardWidget]
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "drilldown-test",
            title: "Drilldown Test",
            project: project,
            range: "1h",
            variables: variables,
            queries: queries,
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: widgets.map { DashboardRow(height: .medium, widgets: [$0]) }
                )
            ]
        )
    }

    private static func makeMetricResult(name: String) -> MetricQueryResult {
        let start = baseNow.addingTimeInterval(-180)
        let end = baseNow.addingTimeInterval(-60)
        let summary = ["p50": 50.0, "p95": 180.0, "p99": 245.0, "avg": 95.0]
        let points = [
            MetricPoint(timestamp: start, values: summary, count: 10),
            MetricPoint(timestamp: end, values: summary, count: 10),
        ]
        let series = MetricSeries(
            name: name, type: .distribution, unit: "ms",
            labels: ["service": "checkout-api"], points: points, summary: summary
        )
        return MetricQueryResult(name: name, from: start, to: end, step: 60, series: [series])
    }

    private static func makeDistributionResult(name: String) -> MetricDistributionResult {
        let series = MetricDistributionSeries(
            type: .distribution, unit: "ms", labels: ["region": "us-east"],
            count: 20, min: 10, max: 250, relativeAccuracy: 0.01,
            buckets: [MetricDistributionBucket(lower: 10, upper: 250, count: 20)]
        )
        return MetricDistributionResult(
            name: name, from: baseNow.addingTimeInterval(-3_600), to: baseNow, series: [series]
        )
    }

    private static func makeFormulaData() -> DashboardFormulaWidgetData {
        DashboardFormulaWidgetData(
            from: baseNow.addingTimeInterval(-3_600), to: baseNow, step: 60,
            primary: BatchFormulaResult(
                name: "f0", output: .scalar,
                series: [BatchMetricSeries(value: 0.05)]
            )
        )
    }
}
