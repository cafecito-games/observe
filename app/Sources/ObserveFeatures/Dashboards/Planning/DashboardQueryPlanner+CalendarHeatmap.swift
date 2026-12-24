// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private static let calendarHeatmapAdditiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]
    private static let calendarHeatmapPercentileAggregations: Set<MetricAggregation> = [.p50, .p90, .p95, .p99]

    private struct CalendarHeatmapScope {
        let widget: DashboardWidget
        let source: ResolvedSource
        let project: String?
        let window: DashboardAbsoluteWindow
        let step: TimeInterval
        let whereFilters: [DashboardCanonicalFilter]
    }

    internal static func validateCalendarHeatmapOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if let timeZone = widget.timeZone, !timeZone.isEmpty {
            if widgetType != .calendarHeatmap {
                throw .invalidWidgetConfiguration(
                    reason: "time_zone is only supported on calendar_heatmap widgets"
                )
            }
            if !DashboardTimeZoneResolver.isValid(timeZone) {
                throw .invalidWidgetConfiguration(
                    reason: "invalid time_zone '\(timeZone)' (must be \"UTC\" or a valid IANA Area/Location identifier)"
                )
            }
        }
        if widget.weekStart != nil && widgetType != .calendarHeatmap {
            throw .invalidWidgetConfiguration(
                reason: "week_start is only supported on calendar_heatmap widgets"
            )
        }
        if widget.colourScale != nil && widgetType != .calendarHeatmap {
            throw .invalidWidgetConfiguration(
                reason: "colour_scale is only supported on calendar_heatmap widgets"
            )
        }
    }

    internal static func compileCalendarHeatmapWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "calendar_heatmap widget does not support formula")
        }
        try validateCalendarHeatmapWidgetConstraints(widget)

        let source = try resolveMetricOrLogSource(widget, widgetType: .calendarHeatmap, context: context)
        try validateCalendarHeatmapNamedQuery(widget: widget, namedQuery: source.namedQuery)

        let zoneIdentifier = widget.effectiveTimeZone
        guard let resolvedTimeZone = DashboardTimeZoneResolver.resolve(zoneIdentifier) else {
            throw .invalidWidgetConfiguration(
                reason:
                    "invalid time_zone '\(zoneIdentifier)' (must be \"UTC\" or a valid IANA Area/Location identifier)"
            )
        }

        let resolvedProject = try resolveEffectiveProject(
            widget: widget, namedQuery: source.namedQuery, context: context
        )
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: source.namedQuery, context: context)
        let step = CalendarHeatmapStepResolver.resolveStep(for: window, in: resolvedTimeZone)
        let resolvedWhere = try resolveMergedWhereFilters(
            widget: widget, namedQuery: source.namedQuery, context: context
        )

        let scope = CalendarHeatmapScope(
            widget: widget,
            source: source,
            project: resolvedProject,
            window: window,
            step: step,
            whereFilters: resolvedWhere
        )

        switch source.querySource {
        case .metrics:
            return try compileCalendarHeatmapMetricExecution(scope: scope)
        case .logs:
            return try compileCalendarHeatmapLogExecution(scope: scope, context: context)
        }
    }

    private static func validateCalendarHeatmapWidgetConstraints(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        if !widget.groupBy.isEmpty {
            throw .invalidGroupBy(
                reason: "calendar_heatmap buckets a single series and does not accept group_by"
            )
        }
        if (widget.top ?? 0) != 0 {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap buckets a single series and does not accept top"
            )
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.step) != nil {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap derives bucket step from time_zone and does not accept step"
            )
        }
        if (widget.limit ?? 0) != 0 {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap counts all matching telemetry in the window and does not accept limit"
            )
        }
    }

    private static func validateCalendarHeatmapNamedQuery(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) {
        guard let namedQuery else {
            return
        }
        let queryName = DashboardVariableResolver.normalizeOptionalRawString(widget.query) ?? ""
        if !namedQuery.groupBy.isEmpty {
            throw .invalidGroupBy(
                reason: "calendar_heatmap requires an ungrouped query, but '\(queryName)' sets group_by"
            )
        }
        if (namedQuery.top ?? 0) != 0 {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap requires a single series, but '\(queryName)' sets top"
            )
        }
        if DashboardVariableResolver.normalizeOptionalRawString(namedQuery.step) != nil {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap derives bucket step from time_zone; omit step on query '\(queryName)'"
            )
        }
    }

    private static func compileCalendarHeatmapMetricExecution(
        scope: CalendarHeatmapScope
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if let namedQuery = scope.source.namedQuery {
            try validateNamedMetricQuery(namedQuery)
        }
        guard let metricName = scope.source.metricName else {
            throw .invalidDataSource(
                reason: "calendar_heatmap widget requires a metric or log query or inline metric/source"
            )
        }
        let effectiveAgg = try resolveCalendarHeatmapAggregation(
            widget: scope.widget,
            namedQuery: scope.source.namedQuery
        )
        if DashboardVariableResolver.normalizeOptionalRawString(scope.widget.search) != nil {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap with a metric source does not support log search"
            )
        }
        if !scope.widget.levels.isEmpty {
            throw .invalidWidgetConfiguration(
                reason: "calendar_heatmap with a metric source does not support log levels"
            )
        }

        let request = CanonicalMetricRequest(
            project: scope.project,
            name: metricName,
            window: scope.window,
            step: scope.step,
            aggregations: [effectiveAgg],
            whereFilters: scope.whereFilters,
            groupBy: [],
            top: nil
        )
        return .executable(DashboardWidgetExecution(primaryRequest: .metric(request)))
    }

    private static func resolveCalendarHeatmapAggregation(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) -> MetricAggregation {
        guard let effectiveAgg = widget.aggregation ?? namedQuery?.aggregation else {
            throw .invalidAggregation(
                reason: "calendar_heatmap requires an additive aggregation (sum, count, or rate)"
            )
        }
        if !calendarHeatmapAdditiveAggregations.contains(effectiveAgg) {
            if calendarHeatmapPercentileAggregations.contains(effectiveAgg) {
                throw .invalidAggregation(
                    reason: "calendar_heatmap does not allow percentile aggregation '\(effectiveAgg.rawValue)'; "
                        + "only sum, count, and rate are additive"
                )
            }
            throw .invalidAggregation(
                reason: "calendar_heatmap does not allow non-additive aggregation '\(effectiveAgg.rawValue)'; "
                    + "only sum, count, and rate are additive"
            )
        }
        return effectiveAgg
    }

    private static func compileCalendarHeatmapLogExecution(
        scope: CalendarHeatmapScope,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let namedQuery = scope.source.namedQuery
        if let namedQuery {
            try validateNamedLogQuery(namedQuery)
        }
        if scope.widget.aggregation != nil {
            throw .invalidAggregation(
                reason: "calendar_heatmap with source logs counts matching logs per day and does not accept agg"
            )
        }

        let rawSearch =
            DashboardVariableResolver.normalizeOptionalRawString(scope.widget.search)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.search)
        let resolvedSearch = try substituteOptionalString(rawSearch, context: context)
        let levels = scope.widget.levels.isEmpty ? (namedQuery?.levels ?? []) : scope.widget.levels

        let leafQuery = CanonicalBatchMetricQuery(
            name: "logs",
            source: .logs,
            project: scope.project,
            metric: nil,
            search: resolvedSearch,
            levels: levels,
            whereFilters: scope.whereFilters,
            groupBy: [],
            aggregation: nil
        )
        return buildCalendarHeatmapLogPlan(leafQuery: leafQuery, window: scope.window, step: scope.step)
    }

    private static func buildCalendarHeatmapLogPlan(
        leafQuery: CanonicalBatchMetricQuery,
        window: DashboardAbsoluteWindow,
        step: TimeInterval
    ) -> DashboardWidgetPlanState {
        let formula = CanonicalBatchMetricFormula(name: "daily_logs", expression: "logs", output: .series)
        let batchRequest = CanonicalMetricBatchRequest(
            window: window,
            step: step,
            queries: [leafQuery],
            formulas: [formula],
            includeQueries: false
        )
        let primarySpec = FormulaOutputSemanticSpec(
            expression: "logs", output: .series, aggregation: nil,
            aggregationOrder: nil, top: nil, compare: nil
        )
        let semanticIdentity = FormulaWidgetSemanticIdentity(
            leafQueries: [leafQuery],
            helperFormulas: [],
            primarySpec: primarySpec,
            sparklineSpec: nil,
            step: step
        )
        let formulaTarget = DashboardFormulaTarget(
            primaryFormulaName: "daily_logs",
            sparklineFormulaName: nil,
            effectiveAggregation: .count,
            groupedDimensions: [],
            top: nil,
            semanticIdentity: semanticIdentity
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricBatch(batchRequest),
                formulaTarget: formulaTarget
            )
        )
    }
}
