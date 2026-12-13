// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Distinguishes recognized version-1 widget types from opaque forward-compatible widget types.
public enum DashboardWidgetDraftKind: Sendable, Hashable {
    case known(DashboardWidgetType)
    case unsupported(type: String)

    public var rawType: String {
        switch self {
        case .known(let widgetType):
            return widgetType.rawValue
        case .unsupported(let type):
            return type
        }
    }

    public var knownType: DashboardWidgetType? {
        if case .known(let widgetType) = self {
            return widgetType
        }
        return nil
    }

    public var isConfigurable: Bool {
        if case .known = self {
            return true
        }
        return false
    }
}

/// Lossless mutable draft of a dashboard widget with a stable ephemeral SwiftUI UUID.
public struct DashboardWidgetDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public let kind: DashboardWidgetDraftKind

    public internal(set) var title: String?
    public internal(set) var span: Int?

    public internal(set) var project: String?
    public internal(set) var range: String?

    public internal(set) var query: String?
    public internal(set) var formula: String?
    public internal(set) var source: DashboardQuerySource?
    public internal(set) var metric: String?
    public internal(set) var whereFilters: [String: String]
    public internal(set) var groupBy: [String]
    public internal(set) var top: Int?
    public internal(set) var heatmapMode: DashboardHeatmapMode?

    public internal(set) var aggregation: MetricAggregation?
    public internal(set) var aggregationOrder: DashboardAggregationOrder?
    public internal(set) var aggregations: [MetricAggregation]
    public internal(set) var step: String?
    public internal(set) var unit: String?
    public internal(set) var stackMode: DashboardStackMode?
    public internal(set) var histogramMode: DashboardHistogramMode?
    public internal(set) var compare: DashboardCompareMode?
    public internal(set) var sparkline: Bool
    public internal(set) var colourBy: DashboardColourThresholdsDraft?
    public internal(set) var threshold: DashboardThresholdRuleDraft?
    public internal(set) var of: Double?
    public internal(set) var style: DashboardMeterStyle?
    public internal(set) var pieStyle: DashboardPieStyle?
    public internal(set) var showTotal: Bool
    public internal(set) var pieLabels: DashboardPieLabels?
    public internal(set) var orientation: DashboardBarOrientation?
    public internal(set) var barMode: DashboardBarMode?
    public internal(set) var categoryBy: String?
    public internal(set) var seriesBy: String?
    public internal(set) var stateMap: [DashboardStateMappingDraft]
    public internal(set) var xQuery: String?
    public internal(set) var yQuery: String?
    public internal(set) var xLabel: String?
    public internal(set) var yLabel: String?
    public internal(set) var xUnit: String?
    public internal(set) var yUnit: String?
    public internal(set) var maxPoints: Int?

    public internal(set) var ruleset: String?
    public internal(set) var states: [AlertStatus]

    public internal(set) var levels: [LogLevel]
    public internal(set) var search: String?
    public internal(set) var status: IssueStatus?
    public internal(set) var level: EventLevel?
    public internal(set) var orderBy: DashboardIssueOrderBy?
    public internal(set) var service: String?
    public internal(set) var operation: String?
    public internal(set) var name: String?
    public internal(set) var minimumDurationMilliseconds: Double?
    public internal(set) var release: String?
    public internal(set) var environment: String?
    public internal(set) var limit: Int?

    public internal(set) var markdown: String?
    public internal(set) var mermaid: String?
    public internal(set) var bindings: [DashboardDiagramBindingDraft]
    public internal(set) var rawObject: [String: JSONValue]

    public init(
        id: UUID = UUID(),
        kind: DashboardWidgetDraftKind,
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
        sparkline: Bool = false,
        colourBy: DashboardColourThresholdsDraft? = nil,
        threshold: DashboardThresholdRuleDraft? = nil,
        of: Double? = nil,
        style: DashboardMeterStyle? = nil,
        pieStyle: DashboardPieStyle? = nil,
        showTotal: Bool = false,
        pieLabels: DashboardPieLabels? = nil,
        orientation: DashboardBarOrientation? = nil,
        barMode: DashboardBarMode? = nil,
        categoryBy: String? = nil,
        seriesBy: String? = nil,
        stateMap: [DashboardStateMappingDraft] = [],
        xQuery: String? = nil,
        yQuery: String? = nil,
        xLabel: String? = nil,
        yLabel: String? = nil,
        xUnit: String? = nil,
        yUnit: String? = nil,
        maxPoints: Int? = nil,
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
        bindings: [DashboardDiagramBindingDraft] = [],
        rawObject: [String: JSONValue]
    ) {
        (self.id, self.kind, self.title, self.span) = (id, kind, title, span)
        (self.project, self.range, self.query, self.formula) = (project, range, query, formula)
        (self.source, self.metric, self.whereFilters, self.groupBy) = (source, metric, whereFilters, groupBy)
        (self.top, self.heatmapMode, self.aggregation, self.aggregationOrder) = (
            top, heatmapMode, aggregation, aggregationOrder
        )
        (self.aggregations, self.step, self.unit, self.stackMode) = (aggregations, step, unit, stackMode)
        (self.histogramMode, self.compare, self.sparkline, self.colourBy) = (
            histogramMode, compare, sparkline, colourBy
        )
        (self.threshold, self.of, self.style, self.stateMap) = (threshold, of, style, stateMap)
        (self.pieStyle, self.showTotal, self.pieLabels) = (pieStyle, showTotal, pieLabels)
        (self.orientation, self.barMode, self.categoryBy, self.seriesBy) = (orientation, barMode, categoryBy, seriesBy)
        (self.xQuery, self.yQuery, self.xLabel, self.yLabel) = (xQuery, yQuery, xLabel, yLabel)
        (self.xUnit, self.yUnit, self.maxPoints) = (xUnit, yUnit, maxPoints)
        (self.ruleset, self.states, self.levels, self.search) = (ruleset, states, levels, search)
        (self.status, self.level, self.orderBy) = (status, level, orderBy)
        (self.service, self.operation, self.name) = (service, operation, name)
        (self.minimumDurationMilliseconds, self.release, self.environment, self.limit) = (
            minimumDurationMilliseconds, release, environment, limit
        )
        (self.markdown, self.mermaid, self.bindings, self.rawObject) = (markdown, mermaid, bindings, rawObject)
    }
}

extension DashboardWidgetDraft {
    public var rawType: String { kind.rawType }
    public var isConfigurable: Bool { kind.isConfigurable }
    public var isUnsupported: Bool { !kind.isConfigurable }

    public var effectiveAggregationOrder: DashboardAggregationOrder {
        aggregationOrder ?? .before
    }

    public var effectiveMeterStyle: DashboardMeterStyle {
        style ?? .linear
    }

    public var effectiveStackMode: DashboardStackMode {
        stackMode ?? .absolute
    }

    public var effectivePieStyle: DashboardPieStyle {
        pieStyle ?? .pie
    }

    public var effectivePieLabels: DashboardPieLabels {
        pieLabels ?? .percent
    }

    public var effectiveHeatmapMode: DashboardHeatmapMode {
        heatmapMode ?? .group
    }

    public var effectiveBarOrientation: DashboardBarOrientation {
        orientation ?? .horizontal
    }

    public var effectiveBarMode: DashboardBarMode {
        barMode ?? .ranked
    }

    public var effectiveHistogramMode: DashboardHistogramMode {
        histogramMode ?? .bars
    }
    public var effectiveMaxPoints: Int {
        maxPoints ?? DashboardWidget.defaultScatterMaxPoints
    }
    public var unknownFields: [String: JSONValue] {
        switch kind {
        case .known:
            return DashboardEditKnownKeys.extractUnknown(
                from: rawObject,
                knownKeys: DashboardEditKnownKeys.widget
            )
        case .unsupported:
            return DashboardEditKnownKeys.extractUnknown(
                from: rawObject,
                knownKeys: DashboardEditKnownKeys.unsupportedWidgetHeader
            )
        }
    }

    public static func makeKnown(
        id: UUID = UUID(),
        type: DashboardWidgetType,
        title: String? = nil,
        span: Int? = nil,
        markdown: String? = nil,
        mermaid: String? = nil,
        bindings: [DashboardDiagramBindingDraft] = []
    ) -> DashboardWidgetDraft {
        var object: [String: JSONValue] = ["type": .string(type.rawValue)]
        let normalizedTitle = DashboardEditValidation.normalizeOptionalString(title)
        if let normalizedTitle { object["title"] = .string(normalizedTitle) }
        if let span { object["span"] = .integer(Int64(span)) }
        if let markdown, !markdown.isEmpty { object["markdown"] = .string(markdown) }
        if let mermaid, !mermaid.isEmpty { object["mermaid"] = .string(mermaid) }
        if !bindings.isEmpty {
            object["bindings"] = .array(bindings.map { .object($0.synchronizedRawObject()) })
        }
        return DashboardWidgetDraft(
            id: id,
            kind: .known(type),
            title: normalizedTitle,
            span: span,
            markdown: markdown,
            mermaid: mermaid,
            bindings: bindings,
            rawObject: object
        )
    }

    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardWidgetDraft {
        var copy = copyWith(id: newID, kind: kind, rawObject: rawObject)
        copy.bindings = bindings.map { $0.duplicateWithFreshIdentity() }
        return copy
    }

    internal func copyWith(
        id: UUID,
        kind: DashboardWidgetDraftKind,
        rawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var copy = DashboardWidgetDraft(id: id, kind: kind, rawObject: rawObject)
        copy.copyQueryAndVisualizationFields(from: self)
        copy.copyFilterFields(from: self)
        return copy
    }

    private mutating func copyQueryAndVisualizationFields(from source: DashboardWidgetDraft) {
        title = source.title
        span = source.span
        project = source.project
        range = source.range
        query = source.query
        formula = source.formula
        self.source = source.source
        metric = source.metric
        whereFilters = source.whereFilters
        groupBy = source.groupBy
        top = source.top
        heatmapMode = source.heatmapMode
        aggregation = source.aggregation
        aggregationOrder = source.aggregationOrder
        aggregations = source.aggregations
        step = source.step
        unit = source.unit
        stackMode = source.stackMode
        histogramMode = source.histogramMode
        compare = source.compare
        sparkline = source.sparkline
        colourBy = source.colourBy
        threshold = source.threshold
        of = source.of
        style = source.style
        pieStyle = source.pieStyle
        showTotal = source.showTotal
        pieLabels = source.pieLabels
        orientation = source.orientation
        barMode = source.barMode
        categoryBy = source.categoryBy
        seriesBy = source.seriesBy
        stateMap = source.stateMap
        xQuery = source.xQuery
        yQuery = source.yQuery
        xLabel = source.xLabel
        yLabel = source.yLabel
        xUnit = source.xUnit
        yUnit = source.yUnit
        maxPoints = source.maxPoints
    }

    private mutating func copyFilterFields(from source: DashboardWidgetDraft) {
        ruleset = source.ruleset
        states = source.states
        levels = source.levels
        search = source.search
        status = source.status
        level = source.level
        orderBy = source.orderBy
        service = source.service
        operation = source.operation
        name = source.name
        minimumDurationMilliseconds = source.minimumDurationMilliseconds
        release = source.release
        environment = source.environment
        limit = source.limit
        markdown = source.markdown
        mermaid = source.mermaid
        bindings = source.bindings
    }
}
