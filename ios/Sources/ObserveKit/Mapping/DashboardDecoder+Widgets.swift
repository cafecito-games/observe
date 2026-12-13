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
        let visualization = fields.visualization
        let filters = fields.filters
        (self.position, self.kind, self.title, self.span) = (position, .known(widgetType), header.title, header.span)
        (self.project, self.range, self.query, self.formula) = (
            header.project, header.range, header.query, header.formula
        )
        (self.source, self.metric, self.whereFilters, self.groupBy) = (
            header.source, header.metric, header.whereFilters, header.groupBy
        )
        (self.top, self.heatmapMode, self.timeZone, self.weekStart, self.colourScale) = (
            header.top, visualization.heatmapMode, visualization.timeZone,
            visualization.weekStart, visualization.colourScale
        )
        (self.aggregation, self.aggregationOrder, self.aggregations) = (
            visualization.aggregation, visualization.aggregationOrder, visualization.aggregations
        )
        (self.step, self.unit, self.stackMode, self.histogramMode) = (
            visualization.step, visualization.unit, visualization.stackMode, visualization.histogramMode
        )
        (self.compare, self.sparkline) = (visualization.compare, visualization.sparkline)
        (self.compareOffset, self.compareDisplay, self.trendPolarity, self.target) = (
            visualization.compareOffset, visualization.compareDisplay, visualization.trendPolarity, visualization.target
        )
        (self.colourBy, self.threshold, self.annotations) = (
            visualization.colourBy, visualization.threshold, visualization.annotations
        )
        (self.of, self.style, self.stateMap) = (visualization.of, visualization.style, visualization.stateMap)
        (self.steps, self.funnelLayout) = (visualization.steps, visualization.funnelLayout)
        (self.pieStyle, self.showTotal, self.pieLabels) = (
            visualization.pieStyle, visualization.showTotal, visualization.pieLabels
        )
        (self.treemapLabels, self.treemapColour) = (visualization.treemapLabels, visualization.treemapColour)
        (self.orientation, self.barMode, self.categoryBy, self.seriesBy) = (
            visualization.bar.orientation, visualization.bar.barMode,
            visualization.bar.categoryBy, visualization.bar.seriesBy
        )
        (self.xQuery, self.yQuery, self.xLabel, self.yLabel) = (
            visualization.scatter.xQuery, visualization.scatter.yQuery,
            visualization.scatter.xLabel, visualization.scatter.yLabel
        )
        (self.xUnit, self.yUnit, self.maxPoints) = (
            visualization.scatter.xUnit, visualization.scatter.yUnit, visualization.scatter.maxPoints
        )
        (self.freshness, self.statusSort, self.tileValues) = (
            visualization.freshness, visualization.statusSort, visualization.tileValues
        )
        (self.mapScope, self.regionDimension) = (
            visualization.mapScope, visualization.regionDimension
        )
        (self.ruleset, self.states, self.levels, self.search) = (
            filters.ruleset, filters.states, filters.levels, filters.search
        )
        (self.status, self.level, self.orderBy) = (filters.status, filters.level, filters.orderBy)
        (self.service, self.operation, self.name) = (filters.service, filters.operation, filters.name)
        (self.minimumDurationMilliseconds, self.release, self.environment, self.limit) = (
            filters.minimumDurationMilliseconds, filters.release, filters.environment, filters.limit
        )
        (self.columns, self.sort) = (filters.columns, filters.sort)
        (self.markdown, self.mermaid, self.bindings, self.unknownFields) = (
            filters.markdown, filters.mermaid, filters.bindings, fields.unknownFields
        )
    }
}
