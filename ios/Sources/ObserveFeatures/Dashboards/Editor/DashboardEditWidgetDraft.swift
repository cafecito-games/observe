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
    public internal(set) var compareOffset: String?
    public internal(set) var compareDisplay: DashboardCompareDisplay?
    public internal(set) var trendPolarity: DashboardTrendPolarity?
    public internal(set) var target: Double?
    public internal(set) var sparkline: Bool
    public internal(set) var colourBy: DashboardColourThresholdsDraft?
    public internal(set) var threshold: DashboardThresholdRuleDraft?
    public internal(set) var annotations: [DashboardWidgetAnnotationDraft]
    public internal(set) var of: Double?
    public internal(set) var style: DashboardMeterStyle?
    public internal(set) var pieStyle: DashboardPieStyle?
    public internal(set) var showTotal: Bool
    public internal(set) var pieLabels: DashboardPieLabels?
    public internal(set) var treemapLabels: DashboardTreemapLabels?
    public internal(set) var treemapColour: DashboardTreemapColourMode?
    public internal(set) var orientation: DashboardBarOrientation?
    public internal(set) var barMode: DashboardBarMode?
    public internal(set) var categoryBy: String?
    public internal(set) var seriesBy: String?
    public internal(set) var stateMap: [DashboardStateMappingDraft]
    public internal(set) var freshness: String?
    public internal(set) var statusSort: DashboardStatusGridSort?
    public internal(set) var tileValues: Bool
    public internal(set) var xQuery: String?
    public internal(set) var yQuery: String?
    public internal(set) var xLabel: String?
    public internal(set) var yLabel: String?
    public internal(set) var xUnit: String?
    public internal(set) var yUnit: String?
    public internal(set) var maxPoints: Int?
    public internal(set) var timeZone: String?
    public internal(set) var weekStart: DashboardWeekStart?
    public internal(set) var colourScale: DashboardColourScale?
    public internal(set) var steps: [DashboardFunnelStepDraft]
    public internal(set) var funnelLayout: DashboardFunnelLayout?
    public internal(set) var mapScope: DashboardGeoMapScope?
    public internal(set) var regionDimension: String?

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
    public internal(set) var columns: [DashboardTableColumnDraft]
    public internal(set) var sort: DashboardTableSortDraft?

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
        compareOffset: String? = nil,
        compareDisplay: DashboardCompareDisplay? = nil,
        trendPolarity: DashboardTrendPolarity? = nil,
        target: Double? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholdsDraft? = nil,
        threshold: DashboardThresholdRuleDraft? = nil,
        annotations: [DashboardWidgetAnnotationDraft] = [],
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
        stateMap: [DashboardStateMappingDraft] = [],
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
        steps: [DashboardFunnelStepDraft] = [],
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
        columns: [DashboardTableColumnDraft] = [],
        sort: DashboardTableSortDraft? = nil,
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
        (self.timeZone, self.weekStart, self.colourScale) = (timeZone, weekStart, colourScale)
        (self.mapScope, self.regionDimension) = (mapScope, regionDimension)
        (self.ruleset, self.states, self.levels, self.search) = (ruleset, states, levels, search)
        (self.status, self.level, self.orderBy) = (status, level, orderBy)
        (self.service, self.operation, self.name) = (service, operation, name)
        (self.minimumDurationMilliseconds, self.release, self.environment, self.limit) = (
            minimumDurationMilliseconds, release, environment, limit
        )
        (self.columns, self.sort) = (columns, sort)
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

    public var effectiveStatusSort: DashboardStatusGridSort {
        statusSort ?? .name
    }

    public var effectiveTreemapLabels: DashboardTreemapLabels {
        treemapLabels ?? .both
    }

    public var effectiveTreemapColour: DashboardTreemapColourMode {
        treemapColour ?? .parent
    }

    public var effectiveTimeZone: String {
        guard let timeZone, !timeZone.isEmpty else {
            return DashboardWidget.defaultCalendarHeatmapTimeZone
        }
        return timeZone
    }

    public var effectiveWeekStart: DashboardWeekStart {
        weekStart ?? .monday
    }

    public var effectiveColourScale: DashboardColourScale {
        colourScale ?? .sequential
    }

    public var effectiveMapScope: DashboardGeoMapScope {
        mapScope ?? .world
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
    public var effectiveCompareDisplay: DashboardCompareDisplay {
        compareDisplay ?? .both
    }

    public var effectiveMaxPoints: Int {
        maxPoints ?? DashboardWidget.defaultScatterMaxPoints
    }

    public var effectiveFunnelLayout: DashboardFunnelLayout {
        funnelLayout ?? .vertical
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
        copy.columns = columns.map { $0.duplicateWithFreshIdentity() }
        copy.annotations = annotations.map { $0.duplicateWithFreshIdentity() }
        copy.steps = steps.map { $0.duplicateWithFreshIdentity() }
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
        (title, span, project, range) = (source.title, source.span, source.project, source.range)
        (query, formula, self.source, metric) = (source.query, source.formula, source.source, source.metric)
        (whereFilters, groupBy, top, heatmapMode) = (
            source.whereFilters, source.groupBy, source.top, source.heatmapMode
        )
        (aggregation, aggregationOrder, aggregations) = (
            source.aggregation, source.aggregationOrder, source.aggregations
        )
        (step, unit, stackMode, histogramMode) = (source.step, source.unit, source.stackMode, source.histogramMode)
        (compare, compareOffset, compareDisplay, trendPolarity) = (
            source.compare, source.compareOffset, source.compareDisplay, source.trendPolarity
        )
        (target, sparkline, colourBy, threshold) = (source.target, source.sparkline, source.colourBy, source.threshold)
        annotations = source.annotations
        (of, style, pieStyle, showTotal) = (source.of, source.style, source.pieStyle, source.showTotal)
        (pieLabels, treemapLabels, treemapColour) = (source.pieLabels, source.treemapLabels, source.treemapColour)
        (orientation, barMode, categoryBy, seriesBy) = (
            source.orientation, source.barMode, source.categoryBy, source.seriesBy
        )
        (stateMap, freshness, statusSort, tileValues) = (
            source.stateMap, source.freshness, source.statusSort, source.tileValues
        )
        (xQuery, yQuery, xLabel, yLabel) = (source.xQuery, source.yQuery, source.xLabel, source.yLabel)
        (xUnit, yUnit, maxPoints) = (source.xUnit, source.yUnit, source.maxPoints)
        (timeZone, weekStart, colourScale) = (source.timeZone, source.weekStart, source.colourScale)
        (steps, funnelLayout) = (source.steps, source.funnelLayout)
        (mapScope, regionDimension) = (source.mapScope, source.regionDimension)
    }

    private mutating func copyFilterFields(from source: DashboardWidgetDraft) {
        (ruleset, states, levels, search) = (source.ruleset, source.states, source.levels, source.search)
        (status, level, orderBy) = (source.status, source.level, source.orderBy)
        (service, operation, name) = (source.service, source.operation, source.name)
        (minimumDurationMilliseconds, release, environment, limit) = (
            source.minimumDurationMilliseconds, source.release, source.environment, source.limit
        )
        (columns, sort) = (source.columns, source.sort)
        (markdown, mermaid, bindings) = (source.markdown, source.mermaid, source.bindings)
    }
}
