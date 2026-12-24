// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func applyStatusGridMetricConstraints(
        input: MetricExecutionInput,
        window: DashboardAbsoluteWindow,
        step: TimeInterval,
        resolvedGroupBy: [String]
    ) throws(DashboardPlanningError) -> TimeInterval {
        guard input.widgetType == .statusGrid else {
            return step
        }
        if resolvedGroupBy.isEmpty {
            throw .invalidGroupBy(reason: "status_grid widget requires at least one group_by dimension")
        }
        let hasExplicitStep =
            DashboardVariableResolver.normalizeOptionalRawString(input.widget.step) != nil
            || DashboardVariableResolver.normalizeOptionalRawString(input.namedQuery?.step) != nil
        return try validateAndClampStatusGridStep(
            widget: input.widget,
            windowDuration: window.duration,
            step: step,
            hasExplicitStep: hasExplicitStep
        )
    }

    internal static func resolveMetricWireTop(
        for input: MetricExecutionInput
    ) throws(DashboardPlanningError) -> Int? {
        guard input.widgetType == .pie || input.widgetType == .statusGrid || input.widgetType == .geoMap else {
            return try resolveTop(widgetTop: input.widget.top, namedQueryTop: input.namedQuery?.top)
        }
        if let namedQueryTop = input.namedQuery?.top, namedQueryTop > 0 {
            let queryName = input.widget.query ?? ""
            if input.widgetType == .statusGrid {
                throw .invalidWidgetConfiguration(
                    reason:
                        "status_grid widget references query '\(queryName)' which sets top; "
                        + "omit top on the query and set top on the status_grid widget instead "
                        + "so freshness and ordering evaluate all groups"
                )
            }
            if input.widgetType == .geoMap {
                throw .invalidWidgetConfiguration(
                    reason:
                        "geo_map query '\(queryName)' sets top, which truncates regions before mapping; "
                        + "remove top from the query and set top on the widget instead"
                )
            }
            throw .invalidWidgetConfiguration(
                reason:
                    "pie widget references query '\(queryName)' which sets top; "
                    + "omit top on the query and set top on the pie widget instead so shares use the complete total"
            )
        }
        _ = try resolveTop(widgetTop: input.widget.top, namedQueryTop: input.namedQuery?.top)
        return nil
    }

    internal static func validateStatusGridOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        try validateStatusGridFieldOwnership(widget, widgetType: widgetType)
        guard widgetType == .statusGrid else {
            return
        }
        try validateStatusGridRequiredAndConflicts(widget)
    }

    private static func validateStatusGridFieldOwnership(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if let rawFreshness = widget.freshness, !rawFreshness.isEmpty {
            if widgetType != .statusGrid {
                throw .invalidWidgetConfiguration(reason: "freshness is only supported on status_grid widgets")
            }
            let seconds = try parseStrictStatusGridFreshness(rawFreshness)
            if seconds < TimeRange.minimumStep {
                throw .invalidWidgetConfiguration(reason: "freshness '\(rawFreshness)' must be at least 10s")
            }
        }
        if widget.statusSort != nil && widgetType != .statusGrid {
            throw .invalidWidgetConfiguration(reason: "status_sort is only supported on status_grid widgets")
        }
        if widget.tileValues && widgetType != .statusGrid {
            throw .invalidWidgetConfiguration(reason: "tile_values is only supported on status_grid widgets")
        }
    }

    private static func validateStatusGridRequiredAndConflicts(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        if widget.colourBy == nil {
            throw .invalidWidgetConfiguration(
                reason: "status_grid widget requires colour_by thresholds to classify tile health"
            )
        }
        let conflicts: [(Bool, String)] = [
            (widget.compare != nil, "compare is not supported on status_grid widgets"),
            (widget.sparkline, "sparkline is not supported on status_grid widgets"),
            (widget.of != nil, "of is only supported on meter widgets"),
            (widget.threshold != nil, "threshold is not supported on status_grid widgets; use colour_by instead"),
            (!(widget.markdown?.isEmpty ?? true), "markdown is not supported on status_grid widgets"),
        ]
        for (isConflicting, reason) in conflicts where isConflicting {
            throw .invalidWidgetConfiguration(reason: reason)
        }
    }

    internal static func parseStrictStatusGridFreshness(
        _ rawFreshness: String
    ) throws(DashboardPlanningError) -> TimeInterval {
        let trimmed = rawFreshness.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed == rawFreshness,
            let seconds = DashboardDurationParser.parsePositiveDuration(rawFreshness),
            seconds.isFinite
        else {
            throw .invalidDuration(field: "freshness", rawValue: rawFreshness)
        }
        return seconds
    }

    internal static func validateAndClampStatusGridStep(
        widget: DashboardWidget,
        windowDuration: TimeInterval,
        step: TimeInterval,
        hasExplicitStep: Bool
    ) throws(DashboardPlanningError) -> TimeInterval {
        guard let rawFreshness = widget.freshness, !rawFreshness.isEmpty else {
            return step
        }
        let freshnessSeconds = try parseStrictStatusGridFreshness(rawFreshness)
        if freshnessSeconds < TimeRange.minimumStep {
            throw .invalidWidgetConfiguration(
                reason: "freshness '\(rawFreshness)' must be at least 10s"
            )
        }
        if freshnessSeconds > windowDuration {
            throw .invalidWidgetConfiguration(
                reason: "freshness '\(rawFreshness)' must not exceed effective range"
            )
        }
        if hasExplicitStep {
            if freshnessSeconds < step {
                throw .invalidWidgetConfiguration(
                    reason: "freshness '\(rawFreshness)' must be greater than or equal to effective step"
                )
            }
            return step
        }
        return max(TimeRange.minimumStep, min(step, floor(freshnessSeconds)))
    }
}
