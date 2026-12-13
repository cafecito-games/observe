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
        let includePreviousWindow: Bool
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
        case .stat, .meter, .timeseries, .stackedArea, .bar, .pie, .treemap, .heatmap:
            return try compileMetricOrLogWidget(widget, widgetType: widgetType, context: context)
        case .quantileBand:
            return try compileQuantileBandWidget(widget, context: context)
        case .histogram, .boxPlot:
            return try compileDistributionWidget(widget, widgetType: widgetType, context: context)
        case .diagram:
            return try compileDiagramWidget(widget, context: context)
        case .logVolume, .logStream, .alertStatus, .alertList, .issueList, .transactions, .serviceGraph, .sessionHealth,
            .note:
            return try compileNonMetricWidget(
                widget,
                widgetType: widgetType,
                context: context,
                visibleLogStreamCount: &visibleLogStreamCount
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
        if widgetType == .heatmap && source.querySource == .logs {
            throw .invalidDataSource(reason: "heatmap widget requires a metric source, not logs")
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
            aggregations: aggregations,
            includePreviousWindow: false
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
        let includePreviousWindow = widgetType == .stat && widget.compare == .previousWindow
        let input = MetricExecutionInput(
            widget: widget,
            widgetType: widgetType,
            namedQuery: source.namedQuery,
            metricName: metricName,
            aggregations: aggregations,
            includePreviousWindow: includePreviousWindow
        )
        return try buildMetricPlanState(input: input, context: context)
    }

    private static func resolveMetricAggregations(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) -> [MetricAggregation] {
        let effectiveAgg = widget.aggregation ?? namedQuery?.aggregation
        let isStackedBar = widgetType == .bar && widget.effectiveBarMode.isStacked
        guard widgetType == .stackedArea || widgetType == .pie || widgetType == .treemap || isStackedBar else {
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
        let effectiveStep = try resolveEffectiveStep(
            widget: input.widget,
            namedQuery: input.namedQuery,
            window: window,
            now: context.compiledAt
        )
        let resolvedWhere = try resolveMergedWhereFilters(
            widget: input.widget,
            namedQuery: input.namedQuery,
            context: context
        )
        let (resolvedGroupBy, wireTop) = try resolveMetricGroupingAndTop(for: input)

        let primary = CanonicalMetricRequest(
            project: resolvedProject,
            name: input.metricName,
            window: window,
            step: effectiveStep,
            aggregations: input.aggregations,
            whereFilters: resolvedWhere,
            groupBy: resolvedGroupBy,
            top: wireTop
        )
        let previousKey: DashboardRequestKey? =
            input.includePreviousWindow ? .metric(primary.previousWindowRequest) : nil

        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metric(primary),
                previousWindowRequest: previousKey
            )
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
        if input.widgetType == .pie {
            if let namedQueryTop = input.namedQuery?.top, namedQueryTop > 0 {
                let queryName = input.widget.query ?? ""
                throw .invalidWidgetConfiguration(
                    reason:
                        "pie widget references query '\(queryName)' which sets top; "
                        + "omit top on the query and set top on the pie widget instead so shares use the complete total"
                )
            }
            _ = try resolveTop(widgetTop: input.widget.top, namedQueryTop: input.namedQuery?.top)
            return (resolvedGroupBy, nil)
        }
        if input.widgetType == .treemap {
            try validateTreemapMetricGroupingAndTop(
                widget: input.widget,
                namedQuery: input.namedQuery,
                resolvedGroupBy: resolvedGroupBy
            )
            return (resolvedGroupBy, nil)
        }
        let resolvedTop = try resolveTop(widgetTop: input.widget.top, namedQueryTop: input.namedQuery?.top)
        return (resolvedGroupBy, isMultiSeriesBar ? nil : resolvedTop)
    }
}
