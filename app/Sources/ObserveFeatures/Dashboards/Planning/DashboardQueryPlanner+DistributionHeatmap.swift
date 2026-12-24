// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func compileDistributionHeatmapWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateDistributionHeatmapOptions(widget)

        let source = try resolveMetricOrLogSource(widget, widgetType: .heatmap, context: context)
        guard source.querySource == .metrics, let metricName = source.metricName else {
            throw .invalidDataSource(reason: "heatmap widget requires a metric source, not logs")
        }
        if let namedQuery = source.namedQuery {
            try validateNamedMetricQuery(namedQuery)
            if namedQuery.aggregation != nil {
                throw .invalidWidgetConfiguration(
                    reason: "distribution heatmap cannot use a named query with agg"
                )
            }
        }

        let stepSeconds = try resolveDistributionHeatmapStep(widget: widget, namedQuery: source.namedQuery)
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
            top: resolvedTop,
            step: stepSeconds
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricDistribution(primary)
            )
        )
    }

    private static func validateDistributionHeatmapOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let disallowedOptions: [(String, Bool)] = [
            ("formula", DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil),
            ("agg", widget.aggregation != nil),
            ("compare", widget.compare != nil),
            ("sparkline", widget.sparkline),
            ("colour_by", widget.colourBy != nil),
            ("threshold", widget.threshold != nil),
            ("of", widget.of != nil),
            ("ruleset", DashboardVariableResolver.normalizeOptionalRawString(widget.ruleset) != nil),
            ("states", !widget.states.isEmpty),
            ("levels", !widget.levels.isEmpty),
            ("q", DashboardVariableResolver.normalizeOptionalRawString(widget.search) != nil),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", DashboardVariableResolver.normalizeOptionalRawString(widget.service) != nil),
            ("op", DashboardVariableResolver.normalizeOptionalRawString(widget.operation) != nil),
            ("name", DashboardVariableResolver.normalizeOptionalRawString(widget.name) != nil),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", DashboardVariableResolver.normalizeOptionalRawString(widget.release) != nil),
            ("env", DashboardVariableResolver.normalizeOptionalRawString(widget.environment) != nil),
            ("limit", (widget.limit ?? 0) != 0),
            ("markdown", !(widget.markdown?.isEmpty ?? true)),
        ]
        for (optionKey, isSet) in disallowedOptions where isSet {
            throw .invalidWidgetConfiguration(
                reason: "distribution heatmap does not support \(optionKey)"
            )
        }
    }

    private static func resolveDistributionHeatmapStep(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) -> TimeInterval {
        let rawStep =
            DashboardVariableResolver.normalizeOptionalRawString(widget.step)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.step)
        guard let rawStep else {
            throw .invalidWidgetConfiguration(
                reason: "distribution heatmap requires a step on the widget or named query"
            )
        }
        guard let nanoseconds = DashboardDurationParser.parsePositiveDurationNanoseconds(rawStep) else {
            throw .invalidDuration(field: "step", rawValue: rawStep)
        }
        guard DashboardDurationParser.isDivisibleByTenSeconds(rawStep) else {
            throw .invalidWidgetConfiguration(
                reason: "distribution heatmap step must be divisible by 10s"
            )
        }
        return TimeInterval(nanoseconds / 1_000_000_000)
    }
}
