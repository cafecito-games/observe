// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Deterministic canonical JSON encoder for lossless dashboard documents and records.
///
/// Produces compact UTF-8 JSON with sorted object keys and unescaped forward slashes,
/// failing closed if any nested number is non-finite.
internal enum DashboardCanonicalJSON {
    internal struct RecordInput {
        let name: String
        let revision: Int64
        let createdAt: Date
        let updatedAt: Date
        let updatedBy: String
        let document: DashboardDocument
        let unknownFields: [String: JSONValue]
    }

    internal struct DocumentInput {
        let version: Int
        let dashboard: String
        let title: String
        let project: String?
        let range: String
        let refresh: String
        let variables: [DashboardVariable]
        let glance: DashboardGlanceConfig?
        let queries: [String: DashboardNamedQuery]
        let formulas: [String: String]
        let sections: [DashboardSection]
        let unknownFields: [String: JSONValue]
    }

    internal static func encode(_ object: [String: JSONValue]) throws -> Data {
        try validateFiniteNumbers(in: .object(object), path: "")
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        do {
            return try encoder.encode(JSONValue.object(object))
        } catch {
            throw ObserveError.decodingFailed(
                message: "Failed to serialize canonical dashboard JSON: \(error.localizedDescription)"
            )
        }
    }

    internal static func validateFiniteNumbers(in value: JSONValue, path: String) throws {
        switch value {
        case .double(let number):
            guard number.isFinite else {
                let location = path.isEmpty ? "root" : path
                throw ObserveError.decodingFailed(
                    message: "Non-finite numeric value at '\(location)'."
                )
            }
        case .array(let elements):
            for (index, element) in elements.enumerated() {
                let childPath = path.isEmpty ? "[\(index)]" : "\(path)[\(index)]"
                try validateFiniteNumbers(in: element, path: childPath)
            }
        case .object(let dictionary):
            for key in dictionary.keys.sorted() {
                if let element = dictionary[key] {
                    let childPath = path.isEmpty ? key : "\(path).\(key)"
                    try validateFiniteNumbers(in: element, path: childPath)
                }
            }
        case .null, .bool, .integer, .string:
            break
        }
    }

    internal static func encodeRecordFallback(_ input: RecordInput) -> Data {
        let transcoder = ObserveDateTranscoder()
        var object = input.unknownFields
        object["name"] = .string(input.name)
        object["revision"] = .integer(input.revision)
        setString("created_at", try? transcoder.encode(input.createdAt), in: &object)
        setString("updated_at", try? transcoder.encode(input.updatedAt), in: &object)
        object["updated_by"] = .string(input.updatedBy)
        if let decodedDocument = try? JSONDecoder().decode(JSONValue.self, from: input.document.rawJSON) {
            object["document"] = decodedDocument
        } else {
            object["document"] = .object(jsonObject(for: input.document))
        }
        return (try? encode(object)) ?? Data("{}".utf8)
    }

    internal static func encodeDocumentFallback(_ input: DocumentInput) -> Data {
        (try? encode(jsonObject(for: input))) ?? Data("{}".utf8)
    }
}

extension DashboardCanonicalJSON {
    private static func jsonObject(for document: DashboardDocument) -> [String: JSONValue] {
        jsonObject(
            for: DocumentInput(
                version: document.version,
                dashboard: document.dashboard,
                title: document.title,
                project: document.project,
                range: document.range,
                refresh: document.refresh,
                variables: document.variables,
                glance: document.glance,
                queries: document.queries,
                formulas: document.formulas,
                sections: document.sections,
                unknownFields: document.unknownFields
            )
        )
    }

    private static func jsonObject(for input: DocumentInput) -> [String: JSONValue] {
        var object = input.unknownFields
        object["version"] = .integer(Int64(input.version))
        object["dashboard"] = .string(input.dashboard)
        object["title"] = .string(input.title)
        setString("project", input.project, in: &object)
        object["range"] = .string(input.range)
        object["refresh"] = .string(input.refresh)
        setArray("variables", input.variables.map(jsonValue(for:)), in: &object)
        if let glance = input.glance {
            object["glance"] = jsonValue(for: glance)
        }
        setObject("queries", input.queries.mapValues(jsonValue(for:)), in: &object)
        setObject("formulas", input.formulas.mapValues(JSONValue.string), in: &object)
        object["sections"] = .array(input.sections.map(jsonValue(for:)))
        return object
    }

    private static func jsonValue(for variable: DashboardVariable) -> JSONValue {
        var object = variable.unknownFields
        object["name"] = .string(variable.name)
        setString("from", variable.from?.rawValue, in: &object)
        setStringArray("values", variable.values, in: &object)
        setString("default", variable.defaultValue, in: &object)
        return .object(object)
    }

    private static func jsonValue(for glance: DashboardGlanceConfig) -> JSONValue {
        var object = glance.unknownFields
        setStringArray("sections", glance.sections, in: &object)
        setString("dim_after", glance.dimAfter, in: &object)
        setString("alert_takeover", glance.alertTakeover?.rawValue, in: &object)
        return .object(object)
    }

    private static func jsonValue(for query: DashboardNamedQuery) -> JSONValue {
        var object = query.unknownFields
        setString("project", query.project, in: &object)
        setString("source", query.source?.rawValue, in: &object)
        setString("metric", query.metric, in: &object)
        setString("q", query.search, in: &object)
        setStringArray("levels", query.levels.map(\.rawValue), in: &object)
        setObject("where", query.whereFilters.mapValues(JSONValue.string), in: &object)
        setStringArray("group_by", query.groupBy, in: &object)
        setInt("top", query.top, in: &object)
        setString("agg", query.aggregation?.rawValue, in: &object)
        setString("step", query.step, in: &object)
        setString("range", query.range, in: &object)
        return .object(object)
    }

    private static func jsonValue(for section: DashboardSection) -> JSONValue {
        var object = section.unknownFields
        object["id"] = .string(section.id)
        object["title"] = .string(section.title)
        if section.collapsed {
            object["collapsed"] = .bool(true)
        }
        object["rows"] = .array(section.rows.map(jsonValue(for:)))
        return .object(object)
    }

    private static func jsonValue(for row: DashboardRow) -> JSONValue {
        var object = row.unknownFields
        object["height"] = .string(row.height.rawValue)
        object["widgets"] = .array(row.widgets.map(jsonValue(for:)))
        return .object(object)
    }

    private static func jsonValue(for widget: DashboardWidget) -> JSONValue {
        if case .unsupported(_, let rawObject) = widget.kind {
            return .object(rawObject)
        }
        var object = widget.unknownFields
        object["type"] = .string(widget.rawType)
        encodeWidgetHeaderAndQueryFields(widget, into: &object)
        encodeWidgetVisualizationFields(widget, into: &object)
        encodeWidgetFilterFields(widget, into: &object)
        return .object(object)
    }

    private static func encodeWidgetHeaderAndQueryFields(
        _ widget: DashboardWidget,
        into object: inout [String: JSONValue]
    ) {
        setString("title", widget.title, in: &object)
        setInt("span", widget.span, in: &object)
        setString("project", widget.project, in: &object)
        setString("range", widget.range, in: &object)
        setString("query", widget.query, in: &object)
        setString("formula", widget.formula, in: &object)
        setString("source", widget.source?.rawValue, in: &object)
        setString("metric", widget.metric, in: &object)
        setObject("where", widget.whereFilters.mapValues(JSONValue.string), in: &object)
        setStringArray("group_by", widget.groupBy, in: &object)
        setInt("top", widget.top, in: &object)
    }

    private static func encodeWidgetVisualizationFields(
        _ widget: DashboardWidget,
        into object: inout [String: JSONValue]
    ) {
        setString("heatmap_mode", widget.heatmapMode?.rawValue, in: &object)
        setString("time_zone", widget.timeZone, in: &object)
        setString("week_start", widget.weekStart?.rawValue, in: &object)
        setString("colour_scale", widget.colourScale?.rawValue, in: &object)
        setString("agg", widget.aggregation?.rawValue, in: &object)
        setString("agg_order", widget.aggregationOrder?.rawValue, in: &object)
        setStringArray("aggs", widget.aggregations.map(\.rawValue), in: &object)
        setString("step", widget.step, in: &object)
        setString("unit", widget.unit, in: &object)
        setString("stack_mode", widget.stackMode?.rawValue, in: &object)
        setString("histogram_mode", widget.histogramMode?.rawValue, in: &object)
        setString("compare", widget.compare?.rawValue, in: &object)
        setString("compare_offset", widget.compareOffset, in: &object)
        setString("compare_display", widget.compareDisplay?.rawValue, in: &object)
        setString("trend_polarity", widget.trendPolarity?.rawValue, in: &object)
        setFiniteDouble("target", widget.target, in: &object)
        if widget.sparkline {
            object["sparkline"] = .bool(true)
        }
        if let colourBy = widget.colourBy {
            object["colour_by"] = jsonValue(for: colourBy)
        }
        if let threshold = widget.threshold {
            object["threshold"] = jsonValue(for: threshold)
        }
        if !widget.annotations.isEmpty {
            object["annotations"] = .array(widget.annotations.map(jsonValue(for:)))
        }
        setFiniteDouble("of", widget.of, in: &object)
        setString("style", widget.style?.rawValue, in: &object)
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

    private static func encodeWidgetFilterFields(
        _ widget: DashboardWidget,
        into object: inout [String: JSONValue]
    ) {
        setString("ruleset", widget.ruleset, in: &object)
        setStringArray("states", widget.states.map(\.rawValue), in: &object)
        setStringArray("levels", widget.levels.map(\.rawValue), in: &object)
        setString("q", widget.search, in: &object)
        setString("status", widget.status?.rawValue, in: &object)
        setString("level", widget.level?.rawValue, in: &object)
        setString("order_by", widget.orderBy?.rawValue, in: &object)
        setString("service", widget.service, in: &object)
        setString("op", widget.operation, in: &object)
        setString("name", widget.name, in: &object)
        setFiniteDouble("min_ms", widget.minimumDurationMilliseconds, in: &object)
        setString("release", widget.release, in: &object)
        setString("env", widget.environment, in: &object)
        setInt("limit", widget.limit, in: &object)
        setArray("columns", widget.columns.map(jsonValue(for:)), in: &object)
        if let sort = widget.sort {
            object["sort"] = jsonValue(for: sort)
        }
        setString("markdown", widget.markdown, in: &object)
        setString("mermaid", widget.mermaid, in: &object)
        setArray("bindings", widget.bindings.map(jsonValue(for:)), in: &object)
    }

    private static func jsonValue(for column: DashboardTableColumn) -> JSONValue {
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

    private static func jsonValue(for sort: DashboardTableSort) -> JSONValue {
        var object = sort.unknownFields
        object["column"] = .string(sort.column)
        setString("direction", sort.direction?.rawValue, in: &object)
        return .object(object)
    }

    private static func jsonValue(for thresholds: DashboardColourThresholds) -> JSONValue {
        var object = thresholds.unknownFields
        setFiniteDouble("warn_above", thresholds.warnAbove, in: &object)
        setFiniteDouble("critical_above", thresholds.criticalAbove, in: &object)
        setFiniteDouble("warn_below", thresholds.warnBelow, in: &object)
        setFiniteDouble("critical_below", thresholds.criticalBelow, in: &object)
        return .object(object)
    }

    private static func jsonValue(for rule: DashboardThresholdRule) -> JSONValue {
        var object = rule.unknownFields
        object["op"] = .string(rule.op.rawValue)
        setFiniteDouble("value", rule.value, in: &object)
        setString("label", rule.label, in: &object)
        return .object(object)
    }

    private static func jsonValue(for binding: DashboardDiagramBinding) -> JSONValue {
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

    private static func jsonValue(for annotation: DashboardWidgetAnnotation) -> JSONValue {
        var object = annotation.unknownFields
        object["query"] = .string(annotation.query)
        object["kind"] = .string(annotation.kind.rawValue)
        setString("label", annotation.label, in: &object)
        setString("label_field", annotation.labelField, in: &object)
        setInt("limit", annotation.limit, in: &object)
        return .object(object)
    }

    private static func jsonValue(for mapping: DashboardStateMapping) -> JSONValue {
        var object = mapping.unknownFields
        object["label"] = .string(mapping.label)
        object["tone"] = .string(mapping.tone.rawValue)
        setFiniteDouble("value", mapping.value, in: &object)
        setFiniteDouble("min", mapping.min, in: &object)
        setFiniteDouble("max", mapping.max, in: &object)
        return .object(object)
    }

    private static func jsonValue(for step: DashboardFunnelStep) -> JSONValue {
        var object = step.unknownFields
        setString("id", step.id, in: &object)
        object["label"] = .string(step.label)
        setString("query", step.query, in: &object)
        setString("formula", step.formula, in: &object)
        setString("agg", step.aggregation?.rawValue, in: &object)
        return .object(object)
    }

    private static func setString(_ key: String, _ value: String?, in object: inout [String: JSONValue]) {
        if let value { object[key] = .string(value) }
    }

    private static func setInt(_ key: String, _ value: Int?, in object: inout [String: JSONValue]) {
        if let value { object[key] = .integer(Int64(value)) }
    }

    private static func setFiniteDouble(_ key: String, _ value: Double?, in object: inout [String: JSONValue]) {
        if let value, value.isFinite { object[key] = .double(value) }
    }

    private static func setStringArray(_ key: String, _ values: [String], in object: inout [String: JSONValue]) {
        if !values.isEmpty { object[key] = .array(values.map(JSONValue.string)) }
    }

    private static func setArray(_ key: String, _ values: [JSONValue], in object: inout [String: JSONValue]) {
        if !values.isEmpty { object[key] = .array(values) }
    }

    private static func setObject(_ key: String, _ values: [String: JSONValue], in object: inout [String: JSONValue]) {
        if !values.isEmpty { object[key] = .object(values) }
    }
}
