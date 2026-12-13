// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal struct DecodedWidgetHeaderAndQuery {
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

    internal struct DecodedWidgetVisualization {
        let heatmapMode: DashboardHeatmapMode?
        let timeZone: String?
        let weekStart: DashboardWeekStart?
        let colourScale: DashboardColourScale?
        let aggregation: MetricAggregation?
        let aggregationOrder: DashboardAggregationOrder?
        let aggregations: [MetricAggregation]
        let step: String?
        let unit: String?
        let stackMode: DashboardStackMode?
        let histogramMode: DashboardHistogramMode?
        let compare: DashboardCompareMode?
        let compareOffset: String?
        let compareDisplay: DashboardCompareDisplay?
        let trendPolarity: DashboardTrendPolarity?
        let target: Double?
        let sparkline: Bool
        let colourBy: DashboardColourThresholds?
        let threshold: DashboardThresholdRule?
        let annotations: [DashboardWidgetAnnotation]
        let of: Double?
        let style: DashboardMeterStyle?
        let pieStyle: DashboardPieStyle?
        let showTotal: Bool
        let pieLabels: DashboardPieLabels?
        let treemapLabels: DashboardTreemapLabels?
        let treemapColour: DashboardTreemapColourMode?
        let bar: DecodedBarVisualization
        let stateMap: [DashboardStateMapping]
        let scatter: DecodedScatterVisualization
        let freshness: String?
        let statusSort: DashboardStatusGridSort?
        let tileValues: Bool
        let steps: [DashboardFunnelStep]
        let funnelLayout: DashboardFunnelLayout?
        let mapScope: DashboardGeoMapScope?
        let regionDimension: String?
    }

    internal struct DecodedWidgetFilters {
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
        let columns: [DashboardTableColumn]
        let sort: DashboardTableSort?
        let markdown: String?
        let mermaid: String?
        let bindings: [DashboardDiagramBinding]
    }

    internal static func decodeWidgetHeaderAndQuery(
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

    internal struct DecodedBarVisualization {
        let orientation: DashboardBarOrientation?
        let barMode: DashboardBarMode?
        let categoryBy: String?
        let seriesBy: String?
    }

    private struct DecodedStatusGridVisualization {
        let freshness: String?
        let statusSort: DashboardStatusGridSort?
        let tileValues: Bool
    }

    private struct DecodedTreemapVisualization {
        let labels: DashboardTreemapLabels?
        let colour: DashboardTreemapColourMode?
    }

    internal struct DecodedScatterVisualization {
        let xQuery: String?
        let yQuery: String?
        let xLabel: String?
        let yLabel: String?
        let xUnit: String?
        let yUnit: String?
        let maxPoints: Int?
    }

    private struct DecodedCalendarHeatmapVisualization {
        let timeZone: String?
        let weekStart: DashboardWeekStart?
        let colourScale: DashboardColourScale?
    }

    private struct DecodedGeoMapVisualization {
        let mapScope: DashboardGeoMapScope?
        let regionDimension: String?
    }

    internal static func decodeWidgetVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedWidgetVisualization {
        let denominator = try optionalFiniteDouble(in: object, key: "of", path: joinPath(path, "of"))
        if let denominator, denominator <= 0 {
            throw decodingFailure(path: joinPath(path, "of"), reason: "must be a positive finite number")
        }
        let bar = try decodeBarVisualization(object, path: path)
        let statusGrid = try decodeStatusGridVisualization(object, path: path)
        let statComparison = try decodeStatComparisonVisualization(object, path: path)
        let treemap = try decodeTreemapVisualization(object, path: path)
        let scatter = try decodeScatterVisualization(object, path: path)
        let calendarHeatmap = try decodeCalendarHeatmapVisualization(object, path: path)
        let funnel = try decodeFunnelVisualization(object, path: path)
        let geoMap = try decodeGeoMapVisualization(object, path: path)
        return DecodedWidgetVisualization(
            heatmapMode: try optionalStrictEnum(in: object, key: "heatmap_mode", path: joinPath(path, "heatmap_mode")),
            timeZone: calendarHeatmap.timeZone,
            weekStart: calendarHeatmap.weekStart,
            colourScale: calendarHeatmap.colourScale,
            aggregation: try optionalEnum(in: object, key: "agg", path: joinPath(path, "agg")),
            aggregationOrder: try optionalEnum(in: object, key: "agg_order", path: joinPath(path, "agg_order")),
            aggregations: try optionalEnumArray(in: object, key: "aggs", path: joinPath(path, "aggs")),
            step: try optionalNonEmptyString(in: object, key: "step", path: joinPath(path, "step")),
            unit: try optionalNonEmptyString(in: object, key: "unit", path: joinPath(path, "unit")),
            stackMode: try optionalStrictEnum(in: object, key: "stack_mode", path: joinPath(path, "stack_mode")),
            histogramMode: try optionalStrictEnum(
                in: object, key: "histogram_mode", path: joinPath(path, "histogram_mode")
            ),
            compare: try optionalStrictEnum(in: object, key: "compare", path: joinPath(path, "compare")),
            compareOffset: statComparison.compareOffset,
            compareDisplay: statComparison.compareDisplay,
            trendPolarity: statComparison.trendPolarity,
            target: statComparison.target,
            sparkline: try optionalBool(
                in: object, key: "sparkline", defaultValue: false, path: joinPath(path, "sparkline")
            ),
            colourBy: try decodeColourThresholds(in: object, path: joinPath(path, "colour_by")),
            threshold: try decodeThresholdRule(in: object, path: joinPath(path, "threshold")),
            annotations: try decodeWidgetAnnotations(in: object, path: joinPath(path, "annotations")),
            of: denominator,
            style: try optionalStrictEnum(in: object, key: "style", path: joinPath(path, "style")),
            pieStyle: try optionalStrictEnum(in: object, key: "pie_style", path: joinPath(path, "pie_style")),
            showTotal: try optionalStrictBool(
                in: object, key: "show_total", defaultValue: false, path: joinPath(path, "show_total")
            ),
            pieLabels: try optionalStrictEnum(in: object, key: "pie_labels", path: joinPath(path, "pie_labels")),
            treemapLabels: treemap.labels, treemapColour: treemap.colour,
            bar: bar,
            stateMap: try decodeStateMap(in: object, path: joinPath(path, "state_map")),
            scatter: scatter,
            freshness: statusGrid.freshness, statusSort: statusGrid.statusSort, tileValues: statusGrid.tileValues,
            steps: funnel.steps,
            funnelLayout: funnel.layout,
            mapScope: geoMap.mapScope,
            regionDimension: geoMap.regionDimension
        )
    }

    private static func decodeGeoMapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedGeoMapVisualization {
        DecodedGeoMapVisualization(
            mapScope: try optionalStrictEnum(
                in: object,
                key: "map_scope",
                path: joinPath(path, "map_scope")
            ),
            regionDimension: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "region_dimension",
                path: joinPath(path, "region_dimension")
            )
        )
    }

    private static func decodeStatusGridVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedStatusGridVisualization {
        DecodedStatusGridVisualization(
            freshness: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "freshness",
                path: joinPath(path, "freshness")
            ),
            statusSort: try optionalStrictEnum(
                in: object,
                key: "status_sort",
                path: joinPath(path, "status_sort")
            ),
            tileValues: try optionalStrictBool(
                in: object,
                key: "tile_values",
                defaultValue: false,
                path: joinPath(path, "tile_values")
            )
        )
    }

    private static func decodeTreemapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedTreemapVisualization {
        DecodedTreemapVisualization(
            labels: try optionalStrictEnum(
                in: object,
                key: "treemap_labels",
                path: joinPath(path, "treemap_labels")
            ),
            colour: try optionalStrictEnum(
                in: object,
                key: "treemap_colour",
                path: joinPath(path, "treemap_colour")
            )
        )
    }

    private static func decodeScatterVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedScatterVisualization {
        DecodedScatterVisualization(
            xQuery: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_query",
                path: joinPath(path, "x_query")
            ),
            yQuery: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_query",
                path: joinPath(path, "y_query")
            ),
            xLabel: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_label",
                path: joinPath(path, "x_label")
            ),
            yLabel: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_label",
                path: joinPath(path, "y_label")
            ),
            xUnit: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "x_unit",
                path: joinPath(path, "x_unit")
            ),
            yUnit: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "y_unit",
                path: joinPath(path, "y_unit")
            ),
            maxPoints: try decodeStrictOptionalBoundedInt(
                in: object,
                key: "max_points",
                range: 1...DashboardWidget.maxScatterPoints,
                path: joinPath(path, "max_points")
            )
        )
    }

    private static func decodeCalendarHeatmapVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedCalendarHeatmapVisualization {
        DecodedCalendarHeatmapVisualization(
            timeZone: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "time_zone",
                path: joinPath(path, "time_zone")
            ),
            weekStart: try optionalStrictEnum(
                in: object,
                key: "week_start",
                path: joinPath(path, "week_start")
            ),
            colourScale: try optionalStrictEnum(
                in: object,
                key: "colour_scale",
                path: joinPath(path, "colour_scale")
            )
        )
    }

    private struct DecodedFunnelVisualization {
        let steps: [DashboardFunnelStep]
        let layout: DashboardFunnelLayout?
    }

    private static func decodeFunnelVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedFunnelVisualization {
        DecodedFunnelVisualization(
            steps: try decodeFunnelSteps(in: object, path: joinPath(path, "steps")),
            layout: try optionalStrictEnum(
                in: object,
                key: "funnel_layout",
                path: joinPath(path, "funnel_layout")
            )
        )
    }

    private static func decodeBarVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedBarVisualization {
        DecodedBarVisualization(
            orientation: try optionalStrictEnum(
                in: object,
                key: "orientation",
                path: joinPath(path, "orientation")
            ),
            barMode: try optionalStrictEnum(in: object, key: "bar_mode", path: joinPath(path, "bar_mode")),
            categoryBy: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "category_by",
                path: joinPath(path, "category_by")
            ),
            seriesBy: try decodeStrictOptionalNonEmptyString(
                in: object,
                key: "series_by",
                path: joinPath(path, "series_by")
            )
        )
    }

    internal static func decodeWidgetFilters(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedWidgetFilters {
        let minDuration = try optionalFiniteDouble(in: object, key: "min_ms", path: joinPath(path, "min_ms"))
        if let minDuration, minDuration < 0 {
            throw decodingFailure(path: joinPath(path, "min_ms"), reason: "must be a non-negative finite number")
        }
        let issueLevel = try optionalEventLevel(in: object, key: "level", path: joinPath(path, "level"))
        if object["limit"] == .null {
            throw decodingFailure(path: joinPath(path, "limit"), reason: "expected integer")
        }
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
            columns: try decodeTableColumns(in: object, path: joinPath(path, "columns")),
            sort: try decodeTableSort(in: object, path: joinPath(path, "sort")),
            markdown: try optionalVerbatimString(in: object, key: "markdown", path: joinPath(path, "markdown")),
            mermaid: try optionalVerbatimString(in: object, key: "mermaid", path: joinPath(path, "mermaid")),
            bindings: try decodeDiagramBindings(in: object, path: joinPath(path, "bindings"))
        )
    }

    private static func decodeStrictOptionalNonEmptyString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        guard !stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: path, reason: "must not be empty")
        }
        return stringValue
    }

    private static func decodeStrictOptionalBoundedInt(
        in object: [String: JSONValue],
        key: String,
        range: ClosedRange<Int>,
        path: String
    ) throws -> Int? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .integer(let integerValue) = rawValue, let converted = Int(exactly: integerValue) else {
            throw decodingFailure(
                path: path,
                reason: "expected integer between \(range.lowerBound) and \(range.upperBound)"
            )
        }
        guard range.contains(converted) else {
            throw decodingFailure(
                path: path,
                reason: "must be between \(range.lowerBound) and \(range.upperBound) (got \(converted))"
            )
        }
        return converted
    }

    internal static func decodeColourThresholds(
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
                in: colourObject,
                key: "warn_above",
                path: joinPath(path, "warn_above")
            ),
            criticalAbove: try optionalFiniteDouble(
                in: colourObject,
                key: "critical_above",
                path: joinPath(path, "critical_above")
            ),
            warnBelow: try optionalFiniteDouble(
                in: colourObject,
                key: "warn_below",
                path: joinPath(path, "warn_below")
            ),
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
