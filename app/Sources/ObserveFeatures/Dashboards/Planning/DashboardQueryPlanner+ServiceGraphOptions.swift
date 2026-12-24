// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateServiceGraphDisallowedOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let disallowedOptions =
            serviceGraphDisallowedMetricOptions(widget) + serviceGraphDisallowedOperationalOptions(widget)
        for (field, isSet) in disallowedOptions where isSet {
            throw .invalidWidgetConfiguration(reason: "service_graph does not accept \(field)")
        }
    }

    private static func serviceGraphDisallowedMetricOptions(_ widget: DashboardWidget) -> [(String, Bool)] {
        [
            ("where", !widget.whereFilters.isEmpty),
            ("group_by", !widget.groupBy.isEmpty),
            ("top", (widget.top ?? 0) != 0),
            ("heatmap_mode", widget.heatmapMode != nil),
            ("time_zone", !(widget.timeZone?.isEmpty ?? true)),
            ("week_start", widget.weekStart != nil),
            ("colour_scale", widget.colourScale != nil),
            ("agg", widget.aggregation != nil),
            ("agg_order", widget.aggregationOrder != nil),
            ("aggs", !widget.aggregations.isEmpty),
            ("step", !(widget.step?.isEmpty ?? true)),
            ("unit", !(widget.unit?.isEmpty ?? true)),
            ("stack_mode", widget.stackMode != nil),
            ("histogram_mode", widget.histogramMode != nil),
            ("compare", widget.compare != nil),
            ("compare_offset", !(widget.compareOffset?.isEmpty ?? true)),
            ("compare_display", widget.compareDisplay != nil),
            ("trend_polarity", widget.trendPolarity != nil),
            ("target", widget.target != nil),
            ("sparkline", widget.sparkline),
            ("colour_by", widget.colourBy != nil),
            ("threshold", widget.threshold != nil),
            ("annotations", !widget.annotations.isEmpty),
            ("of", widget.of != nil),
            ("style", widget.style != nil),
            ("pie_style", widget.pieStyle != nil),
            ("show_total", widget.showTotal),
            ("labels", widget.pieLabels != nil),
        ]
    }

    private static func serviceGraphDisallowedOperationalOptions(_ widget: DashboardWidget) -> [(String, Bool)] {
        [
            ("treemap_labels", widget.treemapLabels != nil),
            ("treemap_colour", widget.treemapColour != nil),
            ("state_map", !widget.stateMap.isEmpty),
            ("freshness", !(widget.freshness?.isEmpty ?? true)),
            ("status_sort", widget.statusSort != nil),
            ("tile_values", widget.tileValues),
            ("map_scope", widget.mapScope != nil),
            ("region_dimension", !(widget.regionDimension?.isEmpty ?? true)),
            ("x_query", !(widget.xQuery?.isEmpty ?? true)),
            ("y_query", !(widget.yQuery?.isEmpty ?? true)),
            ("x_label", !(widget.xLabel?.isEmpty ?? true)),
            ("y_label", !(widget.yLabel?.isEmpty ?? true)),
            ("x_unit", !(widget.xUnit?.isEmpty ?? true)),
            ("y_unit", !(widget.yUnit?.isEmpty ?? true)),
            ("max_points", widget.maxPoints != nil),
            ("steps", !widget.steps.isEmpty),
            ("funnel_layout", widget.funnelLayout != nil),
            ("ruleset", !(widget.ruleset?.isEmpty ?? true)),
            ("states", !widget.states.isEmpty),
            ("levels", !widget.levels.isEmpty),
            ("q", !(widget.search?.isEmpty ?? true)),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", !(widget.service?.isEmpty ?? true)),
            ("op", !(widget.operation?.isEmpty ?? true)),
            ("name", !(widget.name?.isEmpty ?? true)),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", !(widget.release?.isEmpty ?? true)),
            ("env", !(widget.environment?.isEmpty ?? true)),
            ("columns", !widget.columns.isEmpty),
            ("sort", widget.sort != nil),
            ("markdown", !(widget.markdown?.isEmpty ?? true)),
            ("mermaid", !(widget.mermaid?.isEmpty ?? true)),
            ("bindings", !widget.bindings.isEmpty),
        ]
    }
}
