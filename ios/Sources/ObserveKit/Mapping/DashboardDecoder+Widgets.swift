// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal struct DecodedKnownWidgetFields {
        let headerAndQuery: DecodedWidgetHeaderAndQuery
        let visualization: DecodedWidgetVisualization
        let filters: DecodedWidgetFilters
        let unknownFields: [String: JSONValue]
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
        let fields = DecodedKnownWidgetFields(
            headerAndQuery: try decodeWidgetHeaderAndQuery(object, path: path),
            visualization: try decodeWidgetVisualization(object, path: path),
            filters: try decodeWidgetFilters(object, path: path),
            unknownFields: extractUnknownFields(from: object, knownKeys: widgetKnownKeys)
        )
        return DashboardWidget(position: position, widgetType: widgetType, fields: fields)
    }
}

extension DashboardWidget {
    internal init(
        position: DashboardWidgetPosition,
        widgetType: DashboardWidgetType,
        fields: DashboardDecoder.DecodedKnownWidgetFields
    ) {
        let header = fields.headerAndQuery
        let chart = fields.visualization
        let filters = fields.filters
        let bar = chart.bar
        let scatter = chart.scatter
        (self.position, self.kind, self.title, self.span) = (position, .known(widgetType), header.title, header.span)
        (self.project, self.range, self.query, self.formula) = (
            header.project, header.range, header.query, header.formula
        )
        (self.source, self.metric, self.whereFilters) = (header.source, header.metric, header.whereFilters)
        (self.groupBy, self.top, self.heatmapMode) = (header.groupBy, header.top, chart.heatmapMode)
        (self.timeZone, self.weekStart, self.colourScale) = (chart.timeZone, chart.weekStart, chart.colourScale)
        (self.aggregation, self.aggregationOrder, self.aggregations) = (
            chart.aggregation, chart.aggregationOrder, chart.aggregations
        )
        (self.step, self.unit, self.stackMode) = (chart.step, chart.unit, chart.stackMode)
        (self.histogramMode, self.compare, self.sparkline) = (chart.histogramMode, chart.compare, chart.sparkline)
        (self.compareOffset, self.compareDisplay) = (chart.compareOffset, chart.compareDisplay)
        (self.trendPolarity, self.target, self.colourBy) = (chart.trendPolarity, chart.target, chart.colourBy)
        (self.threshold, self.annotations, self.of, self.style) = (
            chart.threshold, chart.annotations, chart.of, chart.style
        )
        (self.stateMap, self.steps, self.funnelLayout) = (chart.stateMap, chart.steps, chart.funnelLayout)
        (self.pieStyle, self.showTotal, self.pieLabels) = (chart.pieStyle, chart.showTotal, chart.pieLabels)
        (self.treemapLabels, self.treemapColour) = (chart.treemapLabels, chart.treemapColour)
        (self.orientation, self.barMode, self.categoryBy, self.seriesBy) = (
            bar.orientation, bar.barMode, bar.categoryBy, bar.seriesBy
        )
        (self.xQuery, self.yQuery, self.xLabel, self.yLabel) = (
            scatter.xQuery, scatter.yQuery, scatter.xLabel, scatter.yLabel
        )
        (self.xUnit, self.yUnit, self.maxPoints) = (scatter.xUnit, scatter.yUnit, scatter.maxPoints)
        (self.freshness, self.statusSort, self.tileValues) = (chart.freshness, chart.statusSort, chart.tileValues)
        (self.mapScope, self.regionDimension) = (chart.mapScope, chart.regionDimension)
        (self.ruleset, self.states, self.levels, self.search) = (
            filters.ruleset, filters.states, filters.levels, filters.search
        )
        (self.status, self.level, self.orderBy, self.service) = (
            filters.status, filters.level, filters.orderBy, filters.service
        )
        (self.operation, self.name, self.minimumDurationMilliseconds) = (
            filters.operation, filters.name, filters.minimumDurationMilliseconds
        )
        (self.release, self.environment, self.limit) = (filters.release, filters.environment, filters.limit)
        (self.columns, self.sort, self.markdown, self.mermaid) = (
            filters.columns, filters.sort, filters.markdown, filters.mermaid
        )
        (self.bindings, self.unknownFields) = (filters.bindings, fields.unknownFields)
    }
}
