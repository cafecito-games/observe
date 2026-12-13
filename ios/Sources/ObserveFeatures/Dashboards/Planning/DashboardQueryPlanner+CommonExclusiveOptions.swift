// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateWidgetExclusiveCommonOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widget.heatmapMode != nil && widgetType != .heatmap {
            throw .invalidWidgetConfiguration(reason: "heatmap_mode only applies to heatmap widgets")
        }
        if !widget.aggregations.isEmpty && widgetType != .quantileBand {
            throw .invalidAggregation(reason: "aggs is only supported on quantile_band widgets")
        }
        if !widget.columns.isEmpty && widgetType != .table {
            throw .invalidWidgetConfiguration(reason: "columns is only supported on table widgets")
        }
        if widget.sort != nil && widgetType != .table {
            throw .invalidWidgetConfiguration(reason: "sort is only supported on table widgets")
        }
        if widget.style != nil && widgetType != .meter {
            throw .invalidWidgetConfiguration(reason: "style is only supported on meter widgets")
        }
        if let mermaid = widget.mermaid, !mermaid.isEmpty, widgetType != .diagram {
            throw .invalidWidgetConfiguration(reason: "mermaid is only supported on diagram widgets")
        }
        if !widget.bindings.isEmpty && widgetType != .diagram {
            throw .invalidWidgetConfiguration(reason: "bindings is only supported on diagram widgets")
        }
        if !widget.steps.isEmpty && widgetType != .funnel {
            throw .invalidWidgetConfiguration(reason: "steps is only supported on funnel widgets")
        }
        if widget.funnelLayout != nil && widgetType != .funnel {
            throw .invalidWidgetConfiguration(reason: "funnel_layout is only supported on funnel widgets")
        }
    }
}
