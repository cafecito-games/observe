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
    case statusGrid = "status_grid"
    case histogram
    case boxPlot = "box_plot"
    case stateTimeline = "state_timeline"
    case issueList = "issue_list"
    case alertList = "alert_list"
    case logStream = "log_stream"
    case transactions
    case serviceGraph = "service_graph"
    case diagram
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

/// Selects whether a scalar formula widget aggregates each operand before evaluating the formula
/// (`.before`, default) or evaluates the formula per bucket before aggregating (`.after`).
public enum DashboardAggregationOrder: String, Sendable, Hashable, CaseIterable, Codable {
    case before
    case after
}

/// Visual presentation style for `meter` widgets (`.linear` by default, or `.radial`).
public enum DashboardMeterStyle: String, Sendable, Hashable, CaseIterable, Codable {
    case linear
    case radial
}

/// Selects whether a `stacked_area` widget stacks raw additive values (`.absolute`, default)
/// or normalizes each positive-total bucket to 100% shares (`.percent`).
public enum DashboardStackMode: String, Sendable, Hashable, CaseIterable, Codable {
    case absolute
    case percent
}

/// Supported visualization modes for `heatmap` dashboard widgets.
public enum DashboardHeatmapMode: String, Sendable, Hashable, CaseIterable, Codable {
    case group
    case distribution
}

/// Supported historical comparison modes for `stat` (`previous_window`) and `timeseries`
/// (`previous_window` or a positive Go duration offset such as `"24h"` or `"168h"`).
public enum DashboardCompareMode: RawRepresentable, Sendable, Hashable, Codable {
    case previousWindow
    case offset(String)

    public var rawValue: String {
        switch self {
        case .previousWindow:
            return "previous_window"
        case .offset(let duration):
            return duration
        }
    }

    /// Explicit positive duration offset in seconds, or `nil` for `.previousWindow` or an invalid duration.
    public var explicitOffsetSeconds: TimeInterval? {
        switch self {
        case .previousWindow:
            return nil
        case .offset(let duration):
            return DashboardDurationParser.parsePositiveDuration(duration)
        }
    }

    public init?(rawValue: String) {
        if rawValue == "previous_window" {
            self = .previousWindow
            return
        }
        guard DashboardDurationParser.parsePositiveDuration(rawValue) != nil else {
            return nil
        }
        self = .offset(rawValue)
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let rawValue = try container.decode(String.self)
        guard let parsed = Self(rawValue: rawValue) else {
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Unsupported dashboard compare mode '\(rawValue)'"
            )
        }
        self = parsed
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

/// Selects whether a `pie` widget renders as a solid pie (`.pie`, default) or a hollow donut ring (`.donut`).
public enum DashboardPieStyle: String, Sendable, Hashable, CaseIterable, Codable {
    case pie
    case donut
}

/// Selects how slice labels are displayed on a `pie` widget.
public enum DashboardPieLabels: String, Sendable, Hashable, CaseIterable, Codable {
    case percent
    case value
    case both
    case none
}

/// Supported issue sort orders for `issue_list` widgets.
public enum DashboardIssueOrderBy: String, Sendable, Hashable, CaseIterable, Codable {
    case events
    case lastSeen = "last_seen"
    case firstSeen = "first_seen"
}

/// Comparison operator for horizontal reference lines on time-series charts.
public enum DashboardThresholdOperator: String, Sendable, Hashable, CaseIterable, Codable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="
}

/// Severity-based colouring thresholds for stat, meter, and bar widgets.
public struct DashboardColourThresholds: Sendable, Hashable {
    public let warnAbove: Double?
    public let criticalAbove: Double?
    public let warnBelow: Double?
    public let criticalBelow: Double?
    public let unknownFields: [String: JSONValue]

    public init(
        warnAbove: Double? = nil,
        criticalAbove: Double? = nil,
        warnBelow: Double? = nil,
        criticalBelow: Double? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.warnAbove = warnAbove
        self.criticalAbove = criticalAbove
        self.warnBelow = warnBelow
        self.criticalBelow = criticalBelow
        self.unknownFields = unknownFields
    }
}

/// Horizontal reference threshold line rendered on time-series chart widgets.
public struct DashboardThresholdRule: Sendable, Hashable {
    public let op: DashboardThresholdOperator
    public let value: Double
    public let label: String?
    public let unknownFields: [String: JSONValue]

    public init(
        op: DashboardThresholdOperator,
        value: Double,
        label: String? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.op = op
        self.value = value
        self.label = label
        self.unknownFields = unknownFields
    }
}

/// Single visualization or informational tile inside a ``DashboardRow``.
///
/// Known version-1 fields are strongly typed for rendering while any unrecognized keys on known
/// widgets remain intact in ``unknownFields``. Unrecognized widget types decode as
/// ``DashboardWidgetKind/unsupported(type:rawObject:)`` with readable ``title``, ``span``,
/// and positional ``position`` preserved.
public struct DashboardWidget: Sendable, Hashable, Identifiable {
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
    public let of: Double?
    public let style: DashboardMeterStyle?
    public let pieStyle: DashboardPieStyle?
    public let showTotal: Bool
    public let pieLabels: DashboardPieLabels?
    public let orientation: DashboardBarOrientation?
    public let barMode: DashboardBarMode?
    public let categoryBy: String?
    public let seriesBy: String?
    public let stateMap: [DashboardStateMapping]
    public let freshness: String?
    public let statusSort: DashboardStatusGridSort?
    public let tileValues: Bool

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

    public let markdown: String?
    public let mermaid: String?
    public let bindings: [DashboardDiagramBinding]
    /// Unrecognized keys retained verbatim on known widgets (or non-header keys on unsupported widgets).
    public let unknownFields: [String: JSONValue]

    /// Wire type string for this widget.
    public var rawType: String {
        kind.rawType
    }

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
        of: Double? = nil,
        style: DashboardMeterStyle? = nil,
        pieStyle: DashboardPieStyle? = nil,
        showTotal: Bool = false,
        pieLabels: DashboardPieLabels? = nil,
        orientation: DashboardBarOrientation? = nil,
        barMode: DashboardBarMode? = nil,
        categoryBy: String? = nil,
        seriesBy: String? = nil,
        stateMap: [DashboardStateMapping] = [],
        freshness: String? = nil,
        statusSort: DashboardStatusGridSort? = nil,
        tileValues: Bool = false,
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
        (self.aggregations, self.step, self.unit, self.stackMode) = (aggregations, step, unit, stackMode)
        (self.histogramMode, self.compare, self.sparkline) = (histogramMode, compare, sparkline)
        (self.compareOffset, self.compareDisplay, self.trendPolarity, self.target) = (
            compareOffset, compareDisplay, trendPolarity, target
        )
        (self.colourBy, self.threshold) = (colourBy, threshold)
        (self.of, self.style, self.stateMap) = (of, style, stateMap)
        (self.pieStyle, self.showTotal, self.pieLabels) = (pieStyle, showTotal, pieLabels)
        (self.orientation, self.barMode, self.categoryBy, self.seriesBy) = (orientation, barMode, categoryBy, seriesBy)
        (self.freshness, self.statusSort, self.tileValues) = (freshness, statusSort, tileValues)
        (self.ruleset, self.states, self.levels, self.search) = (ruleset, states, levels, search)
        (self.status, self.level, self.orderBy) = (status, level, orderBy)
        (self.service, self.operation, self.name) = (service, operation, name)
        (self.minimumDurationMilliseconds, self.release, self.environment, self.limit) = (
            minimumDurationMilliseconds, release, environment, limit
        )
        (self.markdown, self.mermaid, self.bindings, self.unknownFields) = (
            markdown, mermaid, bindings, unknownFields
        )
    }
}
