// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateTreemapOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widgetType == .treemap, let aggregation = widget.aggregation {
            let additiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]
            if !additiveAggregations.contains(aggregation) {
                throw .invalidAggregation(
                    reason: "treemap does not allow non-additive aggregation '\(aggregation.rawValue)'"
                )
            }
        }
        if widget.treemapLabels != nil && widgetType != .treemap {
            throw .invalidWidgetConfiguration(reason: "treemap_labels is only supported on treemap widgets")
        }
        if widget.treemapColour != nil && widgetType != .treemap {
            throw .invalidWidgetConfiguration(reason: "treemap_colour is only supported on treemap widgets")
        }
    }

    internal static func validateTreemapMetricGroupingAndTop(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        resolvedGroupBy: [String]
    ) throws(DashboardPlanningError) {
        guard !resolvedGroupBy.isEmpty else {
            throw .invalidGroupBy(
                reason: "treemap widget requires at least one group_by dimension to define hierarchy levels"
            )
        }
        if let namedQueryTop = namedQuery?.top, namedQueryTop > 0 {
            let queryName = widget.query ?? ""
            throw .invalidWidgetConfiguration(
                reason:
                    "treemap widget references query '\(queryName)' which sets top; "
                    + "omit top on the query and set top on the treemap widget instead "
                    + "so parent totals and per-parent Other use the complete hierarchy"
            )
        }
        _ = try resolveTop(widgetTop: widget.top, namedQueryTop: namedQuery?.top)
    }
}
