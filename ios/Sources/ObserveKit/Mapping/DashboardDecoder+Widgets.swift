// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    private struct DecodedWidgetHeaderAndQuery {
        let title: String?
        let span: Int?
        let project: String?
        let range: String?
        let query: String?
        let formula: String?
        let source: DashboardQuerySource?
        let metric: String?
        let whereFilters: [String: String]
        let groupBy: [String]
        let top: Int?
    }

    private struct DecodedWidgetVisualization {
        let heatmapMode: DashboardHeatmapMode?
        let aggregation: MetricAggregation?
        let aggregationOrder: DashboardAggregationOrder?
        let aggregations: [MetricAggregation]
        let step: String?
        let unit: String?
        let stackMode: DashboardStackMode?
        let compare: DashboardCompareMode?
        let sparkline: Bool
        let colourBy: DashboardColourThresholds?
        let threshold: DashboardThresholdRule?
        let of: Double?
        let style: DashboardMeterStyle?
        let pieStyle: DashboardPieStyle?
        let showTotal: Bool
        let pieLabels: DashboardPieLabels?
    }

    private struct DecodedWidgetFilters {
        let ruleset: String?
        let states: [AlertStatus]
        let levels: [LogLevel]
        let search: String?
        let status: IssueStatus?
        let level: EventLevel?
        let orderBy: DashboardIssueOrderBy?
        let service: String?
        let operation: String?
        let name: String?
        let minimumDurationMilliseconds: Double?
        let release: String?
        let environment: String?
        let limit: Int?
        let markdown: String?
    }

    internal static func decodeRows(
        in object: [String: JSONValue],
        sectionID: String,
        path: String
    ) throws -> [DashboardRow] {
        guard let rawValue = object["rows"], case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "required array of rows is missing or invalid")
        }
        return try elements.enumerated().map { rowIndex, element in
            let rowPath = "\(path)[\(rowIndex)]"
            guard case .object(let rowObject) = element else {
                throw decodingFailure(path: rowPath, reason: "expected JSON object")
            }
            let height: DashboardRowHeight = try requireEnum(
                in: rowObject,
                key: "height",
                path: joinPath(rowPath, "height")
            )
            let widgets = try decodeWidgets(
                in: rowObject,
                sectionID: sectionID,
                rowIndex: rowIndex,
                path: joinPath(rowPath, "widgets")
            )
            return DashboardRow(
                height: height,
                widgets: widgets,
                unknownFields: extractUnknownFields(from: rowObject, knownKeys: rowKnownKeys)
            )
        }
    }

    internal static func decodeWidgets(
        in object: [String: JSONValue],
        sectionID: String,
        rowIndex: Int,
        path: String
    ) throws -> [DashboardWidget] {
        guard let rawValue = object["widgets"], case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "required array of widgets is missing or invalid")
        }
        return try elements.enumerated().map { widgetIndex, element in
            let widgetPath = "\(path)[\(widgetIndex)]"
            guard case .object(let widgetObject) = element else {
                throw decodingFailure(path: widgetPath, reason: "expected JSON object")
            }
            let position = DashboardWidgetPosition(
                sectionID: sectionID,
                rowIndex: rowIndex,
                widgetIndex: widgetIndex
            )
            return try decodeWidget(widgetObject, position: position, path: widgetPath)
        }
    }

    internal static func decodeWidget(
        _ object: [String: JSONValue],
        position: DashboardWidgetPosition,
        path: String
    ) throws -> DashboardWidget {
        let rawType = try requireNonEmptyString(in: object, key: "type", path: joinPath(path, "type"))
        guard let knownType = DashboardWidgetType(rawValue: rawType) else {
            return decodeUnsupportedWidget(object, rawType: rawType, position: position)
        }
        return try decodeKnownWidget(object, widgetType: knownType, position: position, path: path)
    }

    private static func decodeUnsupportedWidget(
        _ object: [String: JSONValue],
        rawType: String,
        position: DashboardWidgetPosition
    ) -> DashboardWidget {
        let title: String?
        if case .string(let rawTitle) = object["title"] {
            title = DomainMapper.optionalNonEmpty(rawTitle)
        } else {
            title = nil
        }

        let span = readableUnsupportedSpan(from: object["span"])

        return DashboardWidget(
            position: position,
            kind: .unsupported(type: rawType, rawObject: object),
            title: title,
            span: span,
            unknownFields: extractUnknownFields(from: object, knownKeys: unsupportedWidgetHeaderKeys)
        )
    }

    private static func readableUnsupportedSpan(from rawValue: JSONValue?) -> Int? {
        guard case .integer(let rawSpan) = rawValue,
            let parsedSpan = Int(exactly: rawSpan),
            (1...DashboardDocument.rowColumns).contains(parsedSpan)
        else {
            return nil
        }
        return parsedSpan
    }

    private static func decodeKnownWidget(
        _ object: [String: JSONValue],
        widgetType: DashboardWidgetType,
        position: DashboardWidgetPosition,
        path: String
    ) throws -> DashboardWidget {
        let headerAndQuery = try decodeWidgetHeaderAndQuery(object, path: path)
        let visualization = try decodeWidgetVisualization(object, path: path)
        let filters = try decodeWidgetFilters(object, path: path)

        return DashboardWidget(
            position: position,
            kind: .known(widgetType),
            title: headerAndQuery.title,
            span: headerAndQuery.span,
            project: headerAndQuery.project,
            range: headerAndQuery.range,
            query: headerAndQuery.query,
            formula: headerAndQuery.formula,
            source: headerAndQuery.source,
            metric: headerAndQuery.metric,
            whereFilters: headerAndQuery.whereFilters,
            groupBy: headerAndQuery.groupBy,
            top: headerAndQuery.top,
            heatmapMode: visualization.heatmapMode,
            aggregation: visualization.aggregation,
            aggregationOrder: visualization.aggregationOrder,
            aggregations: visualization.aggregations,
            step: visualization.step,
            unit: visualization.unit,
            stackMode: visualization.stackMode,
            compare: visualization.compare,
            sparkline: visualization.sparkline,
            colourBy: visualization.colourBy,
            threshold: visualization.threshold,
            of: visualization.of,
            style: visualization.style,
            pieStyle: visualization.pieStyle,
            showTotal: visualization.showTotal,
            pieLabels: visualization.pieLabels,
            ruleset: filters.ruleset,
            states: filters.states,
            levels: filters.levels,
            search: filters.search,
            status: filters.status,
            level: filters.level,
            orderBy: filters.orderBy,
            service: filters.service,
            operation: filters.operation,
            name: filters.name,
            minimumDurationMilliseconds: filters.minimumDurationMilliseconds,
            release: filters.release,
            environment: filters.environment,
            limit: filters.limit,
            markdown: filters.markdown,
            unknownFields: extractUnknownFields(from: object, knownKeys: widgetKnownKeys)
        )
    }

    private static func decodeWidgetHeaderAndQuery(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedWidgetHeaderAndQuery {
        let span = try optionalBoundedInt(
            in: object,
            key: "span",
            range: 1...DashboardDocument.rowColumns,
            path: joinPath(path, "span")
        )
        return DecodedWidgetHeaderAndQuery(
            title: try optionalNonEmptyString(in: object, key: "title", path: joinPath(path, "title")),
            span: span,
            project: try optionalNonEmptyString(in: object, key: "project", path: joinPath(path, "project")),
            range: try optionalNonEmptyString(in: object, key: "range", path: joinPath(path, "range")),
            query: try optionalNonEmptyString(in: object, key: "query", path: joinPath(path, "query")),
            formula: try optionalNonEmptyString(in: object, key: "formula", path: joinPath(path, "formula")),
            source: try optionalEnum(in: object, key: "source", path: joinPath(path, "source")),
            metric: try optionalNonEmptyString(in: object, key: "metric", path: joinPath(path, "metric")),
            whereFilters: try optionalStringDictionary(
                in: object,
                key: "where",
                requireNonEmptyKeys: false,
                path: joinPath(path, "where")
            ),
            groupBy: try optionalStringArray(in: object, key: "group_by", path: joinPath(path, "group_by")),
            top: try optionalNonNegativeInt(in: object, key: "top", path: joinPath(path, "top"))
        )
    }

    private static func decodeWidgetVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedWidgetVisualization {
        let denominator = try optionalFiniteDouble(in: object, key: "of", path: joinPath(path, "of"))
        if let denominator, denominator <= 0 {
            throw decodingFailure(path: joinPath(path, "of"), reason: "must be a positive finite number")
        }
        return DecodedWidgetVisualization(
            heatmapMode: try optionalStrictEnum(
                in: object,
                key: "heatmap_mode",
                path: joinPath(path, "heatmap_mode")
            ),
            aggregation: try optionalEnum(in: object, key: "agg", path: joinPath(path, "agg")),
            aggregationOrder: try optionalEnum(in: object, key: "agg_order", path: joinPath(path, "agg_order")),
            aggregations: try optionalEnumArray(in: object, key: "aggs", path: joinPath(path, "aggs")),
            step: try optionalNonEmptyString(in: object, key: "step", path: joinPath(path, "step")),
            unit: try optionalNonEmptyString(in: object, key: "unit", path: joinPath(path, "unit")),
            stackMode: try optionalStrictEnum(in: object, key: "stack_mode", path: joinPath(path, "stack_mode")),
            compare: try optionalEnum(in: object, key: "compare", path: joinPath(path, "compare")),
            sparkline: try optionalBool(
                in: object,
                key: "sparkline",
                defaultValue: false,
                path: joinPath(path, "sparkline")
            ),
            colourBy: try decodeColourThresholds(in: object, path: joinPath(path, "colour_by")),
            threshold: try decodeThresholdRule(in: object, path: joinPath(path, "threshold")),
            of: denominator,
            style: try optionalStrictEnum(in: object, key: "style", path: joinPath(path, "style")),
            pieStyle: try optionalStrictEnum(in: object, key: "pie_style", path: joinPath(path, "pie_style")),
            showTotal: try optionalStrictBool(
                in: object,
                key: "show_total",
                defaultValue: false,
                path: joinPath(path, "show_total")
            ),
            pieLabels: try optionalStrictEnum(in: object, key: "pie_labels", path: joinPath(path, "pie_labels"))
        )
    }

    private static func decodeWidgetFilters(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedWidgetFilters {
        let minDuration = try optionalFiniteDouble(in: object, key: "min_ms", path: joinPath(path, "min_ms"))
        if let minDuration, minDuration < 0 {
            throw decodingFailure(path: joinPath(path, "min_ms"), reason: "must be a non-negative finite number")
        }
        let issueLevel = try optionalEventLevel(in: object, key: "level", path: joinPath(path, "level"))
        return DecodedWidgetFilters(
            ruleset: try optionalNonEmptyString(in: object, key: "ruleset", path: joinPath(path, "ruleset")),
            states: try optionalEnumArray(in: object, key: "states", path: joinPath(path, "states")),
            levels: try optionalLogLevels(in: object, key: "levels", path: joinPath(path, "levels")),
            search: try optionalNonEmptyString(in: object, key: "q", path: joinPath(path, "q")),
            status: try optionalEnum(in: object, key: "status", path: joinPath(path, "status")),
            level: issueLevel,
            orderBy: try optionalEnum(in: object, key: "order_by", path: joinPath(path, "order_by")),
            service: try optionalNonEmptyString(in: object, key: "service", path: joinPath(path, "service")),
            operation: try optionalNonEmptyString(in: object, key: "op", path: joinPath(path, "op")),
            name: try optionalNonEmptyString(in: object, key: "name", path: joinPath(path, "name")),
            minimumDurationMilliseconds: minDuration,
            release: try optionalNonEmptyString(in: object, key: "release", path: joinPath(path, "release")),
            environment: try optionalNonEmptyString(in: object, key: "env", path: joinPath(path, "env")),
            limit: try optionalNonNegativeInt(in: object, key: "limit", path: joinPath(path, "limit")),
            markdown: try optionalVerbatimString(in: object, key: "markdown", path: joinPath(path, "markdown"))
        )
    }

    private static func decodeColourThresholds(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardColourThresholds? {
        guard let rawValue = object["colour_by"], rawValue != .null else {
            return nil
        }
        guard case .object(let colourObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        return DashboardColourThresholds(
            warnAbove: try optionalFiniteDouble(
                in: colourObject, key: "warn_above", path: joinPath(path, "warn_above")),
            criticalAbove: try optionalFiniteDouble(
                in: colourObject,
                key: "critical_above",
                path: joinPath(path, "critical_above")
            ),
            warnBelow: try optionalFiniteDouble(
                in: colourObject, key: "warn_below", path: joinPath(path, "warn_below")),
            criticalBelow: try optionalFiniteDouble(
                in: colourObject,
                key: "critical_below",
                path: joinPath(path, "critical_below")
            ),
            unknownFields: extractUnknownFields(from: colourObject, knownKeys: colourThresholdsKnownKeys)
        )
    }

    private static func decodeThresholdRule(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardThresholdRule? {
        guard let rawValue = object["threshold"], rawValue != .null else {
            return nil
        }
        guard case .object(let thresholdObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let op: DashboardThresholdOperator = try requireEnum(
            in: thresholdObject,
            key: "op",
            path: joinPath(path, "op")
        )
        let value = try requireFiniteDouble(in: thresholdObject, key: "value", path: joinPath(path, "value"))
        let label = try optionalNonEmptyString(in: thresholdObject, key: "label", path: joinPath(path, "label"))
        return DashboardThresholdRule(
            op: op,
            value: value,
            label: label,
            unknownFields: extractUnknownFields(from: thresholdObject, knownKeys: thresholdRuleKnownKeys)
        )
    }

    private static func optionalStrictBool(
        in object: [String: JSONValue],
        key: String,
        defaultValue: Bool,
        path: String
    ) throws -> Bool {
        guard let rawValue = object[key] else {
            return defaultValue
        }
        guard case .bool(let boolValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected boolean")
        }
        return boolValue
    }
}
