// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardCanonicalJSON {
    internal static func encodeWidgetSpecializedVisualizationFields(
        _ widget: DashboardWidget,
        into object: inout [String: JSONValue]
    ) {
        setString("pie_style", widget.pieStyle?.rawValue, in: &object)
        if widget.showTotal {
            object["show_total"] = .bool(true)
        }
        setString("pie_labels", widget.pieLabels?.rawValue, in: &object)
        setString("treemap_labels", widget.treemapLabels?.rawValue, in: &object)
        setString("treemap_colour", widget.treemapColour?.rawValue, in: &object)
        setString("orientation", widget.orientation?.rawValue, in: &object)
        setString("bar_mode", widget.barMode?.rawValue, in: &object)
        setString("category_by", widget.categoryBy, in: &object)
        setString("series_by", widget.seriesBy, in: &object)
        setArray("state_map", widget.stateMap.map(jsonValue(for:)), in: &object)
        setString("freshness", widget.freshness, in: &object)
        setString("status_sort", widget.statusSort?.rawValue, in: &object)
        if widget.tileValues {
            object["tile_values"] = .bool(true)
        }
        setString("x_query", widget.xQuery, in: &object)
        setString("y_query", widget.yQuery, in: &object)
        setString("x_label", widget.xLabel, in: &object)
        setString("y_label", widget.yLabel, in: &object)
        setString("x_unit", widget.xUnit, in: &object)
        setString("y_unit", widget.yUnit, in: &object)
        setInt("max_points", widget.maxPoints, in: &object)
        setArray("steps", widget.steps.map(jsonValue(for:)), in: &object)
        setString("funnel_layout", widget.funnelLayout?.rawValue, in: &object)
        setString("map_scope", widget.mapScope?.rawValue, in: &object)
        setString("region_dimension", widget.regionDimension, in: &object)
    }

    internal static func jsonValue(for column: DashboardTableColumn) -> JSONValue {
        var object = column.unknownFields
        object["id"] = .string(column.id)
        setString("label", column.label, in: &object)
        setString("query", column.query, in: &object)
        setString("formula", column.formula, in: &object)
        setString("agg", column.aggregation?.rawValue, in: &object)
        setString("agg_order", column.aggregationOrder?.rawValue, in: &object)
        setString("unit", column.unit, in: &object)
        if column.sparkline {
            object["sparkline"] = .bool(true)
        }
        if let colourBy = column.colourBy {
            object["colour_by"] = jsonValue(for: colourBy)
        }
        return .object(object)
    }

    internal static func jsonValue(for sort: DashboardTableSort) -> JSONValue {
        var object = sort.unknownFields
        object["column"] = .string(sort.column)
        setString("direction", sort.direction?.rawValue, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for thresholds: DashboardColourThresholds) -> JSONValue {
        var object = thresholds.unknownFields
        setFiniteDouble("warn_above", thresholds.warnAbove, in: &object)
        setFiniteDouble("critical_above", thresholds.criticalAbove, in: &object)
        setFiniteDouble("warn_below", thresholds.warnBelow, in: &object)
        setFiniteDouble("critical_below", thresholds.criticalBelow, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for rule: DashboardThresholdRule) -> JSONValue {
        var object = rule.unknownFields
        object["op"] = .string(rule.op.rawValue)
        setFiniteDouble("value", rule.value, in: &object)
        setString("label", rule.label, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for binding: DashboardDiagramBinding) -> JSONValue {
        var object = binding.unknownFields
        object["target"] = .string(binding.target)
        setString("label", binding.label, in: &object)
        setString("query", binding.query, in: &object)
        setString("formula", binding.formula, in: &object)
        setString("agg", binding.aggregation?.rawValue, in: &object)
        setString("agg_order", binding.aggregationOrder?.rawValue, in: &object)
        setString("unit", binding.unit, in: &object)
        setFiniteDouble("warn_above", binding.warnAbove, in: &object)
        setFiniteDouble("critical_above", binding.criticalAbove, in: &object)
        setFiniteDouble("warn_below", binding.warnBelow, in: &object)
        setFiniteDouble("critical_below", binding.criticalBelow, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for annotation: DashboardWidgetAnnotation) -> JSONValue {
        var object = annotation.unknownFields
        object["query"] = .string(annotation.query)
        object["kind"] = .string(annotation.kind.rawValue)
        setString("label", annotation.label, in: &object)
        setString("label_field", annotation.labelField, in: &object)
        setInt("limit", annotation.limit, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for mapping: DashboardStateMapping) -> JSONValue {
        var object = mapping.unknownFields
        object["label"] = .string(mapping.label)
        object["tone"] = .string(mapping.tone.rawValue)
        setFiniteDouble("value", mapping.value, in: &object)
        setFiniteDouble("min", mapping.min, in: &object)
        setFiniteDouble("max", mapping.max, in: &object)
        return .object(object)
    }

    internal static func jsonValue(for step: DashboardFunnelStep) -> JSONValue {
        var object = step.unknownFields
        setString("id", step.id, in: &object)
        object["label"] = .string(step.label)
        setString("query", step.query, in: &object)
        setString("formula", step.formula, in: &object)
        setString("agg", step.aggregation?.rawValue, in: &object)
        return .object(object)
    }
}
