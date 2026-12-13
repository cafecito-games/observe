// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private static let defaultQuantileBandAggregations: [MetricAggregation] = [.p50, .p90, .p99]
    private static let percentileAggregations: Set<MetricAggregation> = [.p50, .p90, .p95, .p99]
    private static let additiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]

    internal struct ResolvedSource {
        let querySource: DashboardQuerySource
        let namedQuery: DashboardNamedQuery?
        let metricName: String?
    }

    internal struct MetricExecutionInput {
        let widget: DashboardWidget
        let widgetType: DashboardWidgetType
        let namedQuery: DashboardNamedQuery?
        let metricName: String
        let aggregations: [MetricAggregation]
    }

    internal static func compileWidget(
        _ widget: DashboardWidget,
        context: BoardContext,
        visibleLogStreamCount: inout Int
    ) -> DashboardWidgetPlanState {
        switch widget.kind {
        case .unsupported(let rawType, _):
            return .placeholder(.unsupportedWidgetType(rawType))
        case .known(let widgetType):
            do {
                return try compileKnownWidget(
                    widget,
                    widgetType: widgetType,
                    context: context,
                    visibleLogStreamCount: &visibleLogStreamCount
                )
            } catch {
                return .failed(error)
            }
        }
    }

    private static func compileKnownWidget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext,
        visibleLogStreamCount: inout Int
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateCommonWidgetOptions(widget, widgetType: widgetType)

        switch widgetType {
        case .heatmap where widget.effectiveHeatmapMode == .distribution:
            return try compileDistributionHeatmapWidget(widget, context: context)
        case .stat, .meter, .timeseries, .stackedArea, .bar, .pie, .heatmap, .statusGrid, .stateTimeline:
            return try compileMetricOrLogWidget(widget, widgetType: widgetType, context: context)
        case .quantileBand:
            return try compileQuantileBandWidget(widget, context: context)
        case .histogram, .boxPlot:
            return try compileDistributionWidget(widget, widgetType: widgetType, context: context)
        case .diagram:
            return try compileDiagramWidget(widget, context: context)
        case .table:
            return try compileTableWidget(widget, context: context)
        case .logVolume, .logStream, .alertStatus, .alertList, .issueList, .transactions, .serviceGraph, .sessionHealth,
            .note:
            return try compileNonMetricWidget(
                widget, widgetType: widgetType, context: context, visibleLogStreamCount: &visibleLogStreamCount
            )
        }
    }

    private static func compileMetricOrLogWidget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if widgetType == .meter {
            try validateMeterDenominator(widget.of)
        }

        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            try validateSourceMutualExclusivity(widget)
            if !widget.groupBy.isEmpty {
                throw .invalidGroupBy(
                    reason: "group_by is not valid on a formula widget; group the queries the formula references"
                )
            }
            return try compileFormulaWidget(widget, widgetType: widgetType, context: context)
        }

        let source = try resolveMetricOrLogSource(widget, widgetType: widgetType, context: context)
        let requiresMetrics = widgetType == .heatmap || widgetType == .statusGrid || widgetType == .stateTimeline
        if requiresMetrics && source.querySource == .logs {
            throw .invalidDataSource(reason: "\(widgetType.rawValue) widget requires a metric source, not logs")
        }

        switch source.querySource {
        case .metrics:
            return try compileMetricExecution(
                widget: widget,
                widgetType: widgetType,
                source: source,
                context: context
            )
        case .logs:
            return try compileLogExecution(
                widget: widget,
                widgetType: widgetType,
                namedQuery: source.namedQuery,
                context: context
            )
        }
    }

    private static func compileQuantileBandWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "quantile_band widget does not support formula")
        }
        if widget.aggregation != nil {
            throw .invalidAggregation(
                reason: "quantile_band widget uses aggs (a list of quantiles) rather than a single agg"
            )
        }

        let aggregations = try resolveQuantileBandAggregations(widget.aggregations)
        let source = try resolveMetricOrLogSource(widget, widgetType: .quantileBand, context: context)
        guard source.querySource == .metrics, let metricName = source.metricName else {
            throw .invalidDataSource(reason: "quantile_band widget requires a metric source, not logs")
        }

        let input = MetricExecutionInput(
            widget: widget,
            widgetType: .quantileBand,
            namedQuery: source.namedQuery,
            metricName: metricName,
            aggregations: aggregations
        )
        return try buildMetricPlanState(input: input, context: context)
    }

    private static func resolveQuantileBandAggregations(
        _ raw: [MetricAggregation]
    ) throws(DashboardPlanningError) -> [MetricAggregation] {
        guard !raw.isEmpty else {
            return Self.defaultQuantileBandAggregations
        }
        var seen: Set<MetricAggregation> = []
        for agg in raw {
            guard Self.percentileAggregations.contains(agg) else {
                throw .invalidAggregation(
                    reason: "quantile_band aggregation '\(agg.rawValue)' must be p50, p90, p95, or p99"
                )
            }
            guard seen.insert(agg).inserted else {
                throw .invalidAggregation(reason: "duplicate quantile aggregation '\(agg.rawValue)'")
            }
        }
        guard seen.count >= 2 else {
            throw .invalidAggregation(
                reason: "quantile_band aggs must include at least two distinct percentiles"
            )
        }
        return raw
    }

    private static func compileDistributionWidget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "\(widgetType.rawValue) widget does not support formula")
        }
        let source = try resolveMetricOrLogSource(widget, widgetType: widgetType, context: context)
        guard source.querySource == .metrics, let metricName = source.metricName else {
            throw .invalidDataSource(reason: "\(widgetType.rawValue) widget requires a metric source, not logs")
        }
        if widgetType == .boxPlot {
            try validateBoxPlotOptions(widget, namedQuery: source.namedQuery)
        }
        if let namedQuery = source.namedQuery {
            try validateNamedMetricQuery(namedQuery)
        }

        let resolvedProject = try resolveEffectiveProject(
            widget: widget,
            namedQuery: source.namedQuery,
            context: context
        )
        let window = try resolveEffectiveWindow(
            widget: widget,
            namedQuery: source.namedQuery,
            context: context
        )
        let resolvedWhere = try resolveMergedWhereFilters(
            widget: widget,
            namedQuery: source.namedQuery,
            context: context
        )
        let rawGroupBy = widget.groupBy.isEmpty ? (source.namedQuery?.groupBy ?? []) : widget.groupBy
        let resolvedGroupBy = try validateGroupBy(rawGroupBy)
        let resolvedTop = try resolveTop(widgetTop: widget.top, namedQueryTop: source.namedQuery?.top)

        let primary = CanonicalMetricDistributionRequest(
            project: resolvedProject,
            name: metricName,
            window: window,
            whereFilters: resolvedWhere,
            groupBy: resolvedGroupBy,
            top: resolvedTop
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricDistribution(primary)
            )
        )
    }

    private static func validateBoxPlotOptions(
        _ widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) {
        if widget.aggregation != nil {
            throw .invalidAggregation(reason: "box_plot uses the full distribution and does not accept agg")
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.step) != nil {
            throw .invalidWidgetConfiguration(reason: "box_plot uses the whole window and does not accept step")
        }
        if let namedQuery {
            let hasNamedStep = DashboardVariableResolver.normalizeOptionalRawString(namedQuery.step) != nil
            if namedQuery.aggregation != nil || hasNamedStep {
                let queryName = DashboardVariableResolver.normalizeOptionalRawString(widget.query) ?? ""
                throw .invalidWidgetConfiguration(
                    reason: "box_plot requires a metric query without agg or step, check '\(queryName)'"
                )
            }
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.search) != nil {
            throw .invalidWidgetConfiguration(reason: "box_plot does not support log search")
        }
        if !widget.levels.isEmpty {
            throw .invalidWidgetConfiguration(reason: "box_plot does not support log levels")
        }
    }

    private static func compileMetricExecution(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        source: ResolvedSource,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        guard let metricName = source.metricName else {
            throw .invalidDataSource(reason: "metric name is required for metric query")
        }

        let aggregations = try resolveMetricAggregations(
            widget: widget,
            widgetType: widgetType,
            namedQuery: source.namedQuery
        )
        let input = MetricExecutionInput(
            widget: widget,
            widgetType: widgetType,
            namedQuery: source.namedQuery,
            metricName: metricName,
            aggregations: aggregations
        )
        return try buildMetricPlanState(input: input, context: context)
    }

    private static func resolveMetricAggregations(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) -> [MetricAggregation] {
        let effectiveAgg = widget.aggregation ?? namedQuery?.aggregation
        if widgetType == .statusGrid || widgetType == .stateTimeline {
            return [effectiveAgg ?? .last]
        }
        let isStackedBar = widgetType == .bar && widget.effectiveBarMode.isStacked
        guard widgetType == .stackedArea || widgetType == .pie || isStackedBar else {
            return [effectiveAgg ?? .avg]
        }
        let subject = isStackedBar ? "\(widget.effectiveBarMode.rawValue) bar" : widgetType.rawValue
        guard let effectiveAgg else {
            throw .invalidAggregation(
                reason: "\(subject) requires an additive aggregation (sum, count, or rate)"
            )
        }
        guard Self.additiveAggregations.contains(effectiveAgg) else {
            throw .invalidAggregation(
                reason: "\(subject) does not allow non-additive aggregation '\(effectiveAgg.rawValue)'"
            )
        }
        return [effectiveAgg]
    }

    private static func buildMetricPlanState(
        input: MetricExecutionInput,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if let namedQuery = input.namedQuery {
            try validateNamedMetricQuery(namedQuery)
        }

        let resolvedProject = try resolveEffectiveProject(
            widget: input.widget,
            namedQuery: input.namedQuery,
            context: context
        )
        let window = try resolveEffectiveWindow(
            widget: input.widget,
            namedQuery: input.namedQuery,
            context: context
        )
        let baseStep = try resolveEffectiveStep(
            widget: input.widget, namedQuery: input.namedQuery, window: window, now: context.compiledAt
        )
        let resolvedWhere = try resolveMergedWhereFilters(
            widget: input.widget, namedQuery: input.namedQuery, context: context
        )
        let (resolvedGroupBy, wireTop) = try resolveMetricGroupingAndTop(for: input)
        let effectiveStep = try applyStatusGridMetricConstraints(
            input: input, window: window, step: baseStep, resolvedGroupBy: resolvedGroupBy
        )

        let primary = CanonicalMetricRequest(
            project: resolvedProject, name: input.metricName, window: window, step: effectiveStep,
            aggregations: input.aggregations, whereFilters: resolvedWhere, groupBy: resolvedGroupBy, top: wireTop
        )
        return try finalizeMetricPlanState(primary: primary, input: input, window: window)
    }

    private static func finalizeMetricPlanState(
        primary: CanonicalMetricRequest,
        input: MetricExecutionInput,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if input.widgetType == .timeseries {
            let offsetSeconds = try resolveTimeseriesComparisonOffset(compare: input.widget.compare, window: window)
            let previousKey = offsetSeconds.map { DashboardRequestKey.metric(primary.shiftedBack(by: $0)) }
            return .executable(
                DashboardWidgetExecution(
                    primaryRequest: .metric(primary),
                    previousWindowRequest: previousKey,
                    comparisonOffset: offsetSeconds,
                    allowsBaselineDegradation: offsetSeconds != nil
                )
            )
        }
        let previousKey = try resolveMetricComparisonRequest(
            primary: primary,
            input: input,
            window: window
        )
        return .executable(
            DashboardWidgetExecution(primaryRequest: .metric(primary), previousWindowRequest: previousKey)
        )
    }
    private static func resolveMetricGroupingAndTop(
        for input: MetricExecutionInput
    ) throws(DashboardPlanningError) -> (groupBy: [String], wireTop: Int?) {
        let rawGroupBy = input.widget.groupBy.isEmpty ? (input.namedQuery?.groupBy ?? []) : input.widget.groupBy
        let resolvedGroupBy = try validateGroupBy(rawGroupBy)
        let isMultiSeriesBar = input.widgetType == .bar && input.widget.effectiveBarMode.isMultiSeries
        if isMultiSeriesBar {
            try validateMultiSeriesBarDimensions(
                input.widget,
                effectiveGroupBy: resolvedGroupBy,
                isFormula: false
            )
        }
        let wireTop = try resolveMetricWireTop(for: input)
        return (resolvedGroupBy, isMultiSeriesBar ? nil : wireTop)
    }

    private static func resolveMetricComparisonRequest(
        primary: CanonicalMetricRequest,
        input: MetricExecutionInput,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> DashboardRequestKey? {
        switch try resolveStatComparisonWindowPlan(for: input.widget, widgetType: input.widgetType, window: window) {
        case .none:
            return nil
        case .previousWindow:
            return .metric(primary.previousWindowRequest)
        case .shifted(let offsetSeconds):
            return .metric(primary.shiftedRequest(by: -offsetSeconds))
        }
    }
}
