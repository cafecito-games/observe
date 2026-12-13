// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Positional identity of a widget inside a dashboard document (`section ID + row index + widget index`).
///
/// Dashboard documents intentionally omit server-assigned widget IDs; wire identity is strictly positional.
public struct DashboardWidgetPosition: Sendable, Hashable, Identifiable, CustomStringConvertible {
    public let sectionID: String
    public let rowIndex: Int
    public let widgetIndex: Int

    public var id: String {
        "\(sectionID):\(rowIndex):\(widgetIndex)"
    }

    public var description: String {
        id
    }

    public init(sectionID: String, rowIndex: Int, widgetIndex: Int) {
        self.sectionID = sectionID
        self.rowIndex = rowIndex
        self.widgetIndex = widgetIndex
    }
}

/// Canonical version-1 dashboard widget visualization types.
public enum DashboardWidgetType: String, Sendable, Hashable, CaseIterable, Codable {
    case stat
    case meter
    case alertStatus = "alert_status"
    case sessionHealth = "session_health"
    case timeseries
    case quantileBand = "quantile_band"
    case stackedArea = "stacked_area"
    case logVolume = "log_volume"
    case bar
    case pie
    case heatmap
    case calendarHeatmap = "calendar_heatmap"
    case statusGrid = "status_grid"
    case histogram
    case boxPlot = "box_plot"
    case funnel
    case geoMap = "geo_map"
    case stateTimeline = "state_timeline"
    case treemap
    case scatter
    case issueList = "issue_list"
    case alertList = "alert_list"
    case logStream = "log_stream"
    case transactions
    case serviceGraph = "service_graph"
    case diagram
    case table
    case note
}

/// Forward-compatible widget kind separating recognized version-1 widget types from
/// unrecognized future widget types whose raw JSON object is preserved verbatim.
public enum DashboardWidgetKind: Sendable, Hashable {
    case known(DashboardWidgetType)
    case unsupported(type: String, rawObject: [String: JSONValue])

    /// Wire type string for both recognized and unrecognized widgets.
    public var rawType: String {
        switch self {
        case .known(let widgetType):
            return widgetType.rawValue
        case .unsupported(let type, _):
            return type
        }
    }

    /// Recognized version-1 widget type, or `nil` for `.unsupported`.
    public var knownType: DashboardWidgetType? {
        if case .known(let widgetType) = self {
            return widgetType
        }
        return nil
    }
}

/// Single visualization or informational tile inside a ``DashboardRow``.
///
/// Known version-1 fields are strongly typed for rendering while any unrecognized keys on known
/// widgets remain intact in ``unknownFields``. Unrecognized widget types decode as
/// ``DashboardWidgetKind/unsupported(type:rawObject:)`` with readable ``title``, ``span``,
/// and positional ``position`` preserved.
public struct DashboardWidget: Sendable, Hashable, Identifiable {
    /// Default rendered row cap for `table` widgets when `limit` is omitted or zero.
    public static let defaultTableRowLimit = 50
    /// Default deterministic cap on plotted paired points for `scatter` widgets.
    public static let defaultScatterMaxPoints = 500
    /// Upper bound accepted for `scatter` widget `max_points`.
    public static let maxScatterPoints = 5_000

    public var id: DashboardWidgetPosition {
        position
    }

    public let position: DashboardWidgetPosition
    public let kind: DashboardWidgetKind
    public let title: String?
    public let span: Int?

    public let project: String?
    public let range: String?

    public let query: String?
    public let formula: String?
    public let source: DashboardQuerySource?
    public let metric: String?
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let top: Int?
    public let heatmapMode: DashboardHeatmapMode?
    public let timeZone: String?
    public let weekStart: DashboardWeekStart?
    public let colourScale: DashboardColourScale?

    public let aggregation: MetricAggregation?
    public let aggregationOrder: DashboardAggregationOrder?
    public let aggregations: [MetricAggregation]
    public let step: String?
    public let unit: String?
    public let stackMode: DashboardStackMode?
    public let histogramMode: DashboardHistogramMode?
    public let compare: DashboardCompareMode?
    public let compareOffset: String?
    public let compareDisplay: DashboardCompareDisplay?
    public let trendPolarity: DashboardTrendPolarity?
    public let target: Double?
    public let sparkline: Bool
    public let colourBy: DashboardColourThresholds?
    public let threshold: DashboardThresholdRule?
    public let annotations: [DashboardWidgetAnnotation]
    public let of: Double?
    public let style: DashboardMeterStyle?
    public let pieStyle: DashboardPieStyle?
    public let showTotal: Bool
    public let pieLabels: DashboardPieLabels?
    public let treemapLabels: DashboardTreemapLabels?
    public let treemapColour: DashboardTreemapColourMode?
    public let orientation: DashboardBarOrientation?
    public let barMode: DashboardBarMode?
    public let categoryBy: String?
    public let seriesBy: String?
    public let stateMap: [DashboardStateMapping]
    public let freshness: String?
    public let statusSort: DashboardStatusGridSort?
    public let tileValues: Bool
    public let xQuery: String?
    public let yQuery: String?
    public let xLabel: String?
    public let yLabel: String?
    public let xUnit: String?
    public let yUnit: String?
    public let maxPoints: Int?
    public let steps: [DashboardFunnelStep]
    public let funnelLayout: DashboardFunnelLayout?
    public let mapScope: DashboardGeoMapScope?
    public let regionDimension: String?

    public let ruleset: String?
    public let states: [AlertStatus]

    public let levels: [LogLevel]
    public let search: String?
    public let status: IssueStatus?
    public let level: EventLevel?
    public let orderBy: DashboardIssueOrderBy?
    public let service: String?
    public let operation: String?
    public let name: String?
    public let minimumDurationMilliseconds: Double?
    public let release: String?
    public let environment: String?
    public let limit: Int?
    public let columns: [DashboardTableColumn]
    public let sort: DashboardTableSort?

    public let markdown: String?
    public let mermaid: String?
    public let bindings: [DashboardDiagramBinding]
    /// Unrecognized keys retained verbatim on known widgets (or non-header keys on unsupported widgets).
    public let unknownFields: [String: JSONValue]

    /// Wire type string for this widget.
    public var rawType: String { kind.rawType }

    public init(
        position: DashboardWidgetPosition,
        kind: DashboardWidgetKind,
        title: String? = nil,
        span: Int? = nil,
        project: String? = nil,
        range: String? = nil,
        query: String? = nil,
        formula: String? = nil,
        source: DashboardQuerySource? = nil,
        metric: String? = nil,
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil,
        heatmapMode: DashboardHeatmapMode? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        aggregations: [MetricAggregation] = [],
        step: String? = nil,
        unit: String? = nil,
        stackMode: DashboardStackMode? = nil,
        histogramMode: DashboardHistogramMode? = nil,
        compare: DashboardCompareMode? = nil,
        compareOffset: String? = nil,
        compareDisplay: DashboardCompareDisplay? = nil,
        trendPolarity: DashboardTrendPolarity? = nil,
        target: Double? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholds? = nil,
        threshold: DashboardThresholdRule? = nil,
        annotations: [DashboardWidgetAnnotation] = [],
        of: Double? = nil,
        style: DashboardMeterStyle? = nil,
        pieStyle: DashboardPieStyle? = nil,
        showTotal: Bool = false,
        pieLabels: DashboardPieLabels? = nil,
        treemapLabels: DashboardTreemapLabels? = nil,
        treemapColour: DashboardTreemapColourMode? = nil,
        orientation: DashboardBarOrientation? = nil,
        barMode: DashboardBarMode? = nil,
        categoryBy: String? = nil,
        seriesBy: String? = nil,
        stateMap: [DashboardStateMapping] = [],
        freshness: String? = nil,
        statusSort: DashboardStatusGridSort? = nil,
        tileValues: Bool = false,
        xQuery: String? = nil,
        yQuery: String? = nil,
        xLabel: String? = nil,
        yLabel: String? = nil,
        xUnit: String? = nil,
        yUnit: String? = nil,
        maxPoints: Int? = nil,
        timeZone: String? = nil,
        weekStart: DashboardWeekStart? = nil,
        colourScale: DashboardColourScale? = nil,
        steps: [DashboardFunnelStep] = [],
        funnelLayout: DashboardFunnelLayout? = nil,
        mapScope: DashboardGeoMapScope? = nil,
        regionDimension: String? = nil,
        ruleset: String? = nil,
        states: [AlertStatus] = [],
        levels: [LogLevel] = [],
        search: String? = nil,
        status: IssueStatus? = nil,
        level: EventLevel? = nil,
        orderBy: DashboardIssueOrderBy? = nil,
        service: String? = nil,
        operation: String? = nil,
        name: String? = nil,
        minimumDurationMilliseconds: Double? = nil,
        release: String? = nil,
        environment: String? = nil,
        limit: Int? = nil,
        columns: [DashboardTableColumn] = [],
        sort: DashboardTableSort? = nil,
        markdown: String? = nil,
        mermaid: String? = nil,
        bindings: [DashboardDiagramBinding] = [],
        unknownFields: [String: JSONValue] = [:]
    ) {
        (self.position, self.kind, self.title, self.span) = (position, kind, title, span)
        (self.project, self.range, self.query, self.formula) = (project, range, query, formula)
        (self.source, self.metric, self.whereFilters, self.groupBy) = (source, metric, whereFilters, groupBy)
        (self.top, self.heatmapMode, self.aggregation, self.aggregationOrder) = (
            top, heatmapMode, aggregation, aggregationOrder
        )
        (self.timeZone, self.weekStart, self.colourScale) = (timeZone, weekStart, colourScale)
        (self.aggregations, self.step, self.unit, self.stackMode) = (aggregations, step, unit, stackMode)
        (self.histogramMode, self.compare, self.sparkline) = (histogramMode, compare, sparkline)
        (self.compareOffset, self.compareDisplay, self.trendPolarity, self.target) = (
            compareOffset, compareDisplay, trendPolarity, target
        )
        (self.colourBy, self.threshold, self.annotations) = (colourBy, threshold, annotations)
        (self.of, self.style, self.stateMap) = (of, style, stateMap)
        (self.steps, self.funnelLayout) = (steps, funnelLayout)
        (self.pieStyle, self.showTotal, self.pieLabels) = (pieStyle, showTotal, pieLabels)
        (self.treemapLabels, self.treemapColour) = (treemapLabels, treemapColour)
        (self.orientation, self.barMode, self.categoryBy, self.seriesBy) = (orientation, barMode, categoryBy, seriesBy)
        (self.freshness, self.statusSort, self.tileValues) = (freshness, statusSort, tileValues)
        (self.xQuery, self.yQuery, self.xLabel, self.yLabel) = (xQuery, yQuery, xLabel, yLabel)
        (self.xUnit, self.yUnit, self.maxPoints) = (xUnit, yUnit, maxPoints)
        (self.mapScope, self.regionDimension) = (mapScope, regionDimension)
        (self.ruleset, self.states, self.levels, self.search) = (ruleset, states, levels, search)
        (self.status, self.level, self.orderBy) = (status, level, orderBy)
        (self.service, self.operation, self.name) = (service, operation, name)
        (self.minimumDurationMilliseconds, self.release, self.environment, self.limit) = (
            minimumDurationMilliseconds, release, environment, limit
        )
        (self.columns, self.sort) = (columns, sort)
        (self.markdown, self.mermaid, self.bindings, self.unknownFields) = (
            markdown, mermaid, bindings, unknownFields
        )
    }
}
