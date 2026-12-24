// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Evaluates whether a ``DashboardWidgetDraft`` has the minimum required fields for live preview
/// and server validation, or must display a visible `"Needs configuration"` edit state.
public enum DashboardWidgetConfigurationReadiness: Sendable, Hashable {
    case ready
    case needsConfiguration(reasons: [String])
    case unsupported(rawType: String)

    private static let anyDataSourceTypes: Set<DashboardWidgetType> = [
        .stat, .meter, .timeseries, .bar, .pie, .treemap, .heatmap, .calendarHeatmap, .statusGrid, .stackedArea,
        .geoMap, .stateTimeline,
    ]
    private static let metricOnlyPromptTypes: Set<DashboardWidgetType> = [
        .heatmap, .statusGrid, .geoMap, .stateTimeline,
    ]
    private static let metricOnlySourceTypes: Set<DashboardWidgetType> = [
        .quantileBand, .histogram, .boxPlot,
    ]

    public var needsConfiguration: Bool {
        if case .needsConfiguration = self {
            return true
        }
        return false
    }

    public var primaryReason: String? {
        if case .needsConfiguration(let reasons) = self {
            return reasons.first
        }
        return nil
    }

    /// Evaluates required field completeness for `widget`, mirroring `sdk/go/dashboard/validate_widget.go`.
    public static func evaluate(
        _ widget: DashboardWidgetDraft,
        boardProject: String? = nil
    ) -> DashboardWidgetConfigurationReadiness {
        switch widget.kind {
        case .unsupported(let rawType):
            return .unsupported(rawType: rawType)
        case .known(let widgetType):
            let missing = missingReasons(for: widget, widgetType: widgetType, boardProject: boardProject)
            return missing.isEmpty ? .ready : .needsConfiguration(reasons: missing)
        }
    }

    private static func missingReasons(
        for widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType,
        boardProject: String?
    ) -> [String] {
        let hasQuery = hasNonEmptyText(widget.query)
        let hasFormula = hasNonEmptyText(widget.formula)
        let hasMetric = hasNonEmptyText(widget.metric)
        let hasAnySource = hasQuery || hasFormula || hasMetric || widget.source != nil

        var missing: [String] = []
        if widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution {
            return missingDistributionHeatmapReasons(for: widget, hasQuery: hasQuery, hasMetric: hasMetric)
        }
        if widgetType == .scatter {
            return missingScatterReasons(for: widget)
        }
        if anyDataSourceTypes.contains(widgetType), !hasAnySource {
            let prompt: String
            if widgetType == .calendarHeatmap {
                prompt = "Select a metric, named query, or log source."
            } else if metricOnlyPromptTypes.contains(widgetType) {
                prompt = "Select a metric, metric query, or formula."
            } else {
                prompt = "Select a metric, named query, or formula."
            }
            missing.append(prompt)
        }
        if metricOnlySourceTypes.contains(widgetType), !hasQuery && !hasMetric {
            missing.append("Select a metric or metric query.")
        }
        missing.append(
            contentsOf: missingTypeSpecificReasons(
                for: widget,
                widgetType: widgetType,
                hasQuery: hasQuery,
                hasFormula: hasFormula,
                boardProject: boardProject
            )
        )
        return missing
    }

    private static func missingTypeSpecificReasons(
        for widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType,
        hasQuery: Bool,
        hasFormula: Bool,
        boardProject: String?
    ) -> [String] {
        var missing: [String] = []
        switch widgetType {
        case .statusGrid:
            missing.append(
                contentsOf: missingStatusGridReasons(for: widget, hasQuery: hasQuery, hasFormula: hasFormula))
        case .geoMap:
            if !hasQuery && !hasFormula && widget.groupBy.count != 1 {
                missing.append("Set exactly one group_by dimension for region codes.")
            }
        case .meter:
            if (widget.of ?? 0) <= 0 {
                missing.append("Set a positive target denominator.")
            }
        case .treemap:
            if !hasQuery, !hasFormula, widget.groupBy.isEmpty {
                missing.append("Add at least one group_by dimension to define hierarchy levels.")
            }
        case .serviceGraph:
            if !hasNonEmptyText(widget.project), !hasNonEmptyText(boardProject) {
                missing.append("Set a project on this widget or board.")
            }
        default:
            missing.append(contentsOf: missingStructuralWidgetReasons(for: widget, widgetType: widgetType))
        }
        return missing
    }

    private static func missingStructuralWidgetReasons(
        for widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType
    ) -> [String] {
        switch widgetType {
        case .stateTimeline:
            return widget.stateMap.isEmpty ? ["Add at least one state mapping."] : []
        case .funnel:
            return missingFunnelReasons(for: widget)
        case .note:
            return hasNonEmptyText(widget.markdown) ? [] : ["Add Markdown text for this note."]
        case .diagram:
            return hasNonEmptyText(widget.mermaid) ? [] : ["Add Mermaid diagram source."]
        case .table:
            let hasConfiguredColumn = widget.columns.contains { column in
                hasNonEmptyText(column.query) || hasNonEmptyText(column.formula)
            }
            return hasConfiguredColumn ? [] : ["Add at least one metric or formula column."]
        default:
            return []
        }
    }

    private static func missingStatusGridReasons(
        for widget: DashboardWidgetDraft,
        hasQuery: Bool,
        hasFormula: Bool
    ) -> [String] {
        var reasons: [String] = []
        if !hasQuery && !hasFormula && widget.groupBy.isEmpty {
            reasons.append("Add at least one group_by dimension.")
        }
        if widget.colourBy == nil {
            reasons.append("Configure colour_by thresholds.")
        }
        return reasons
    }

    private static func missingDistributionHeatmapReasons(
        for widget: DashboardWidgetDraft,
        hasQuery: Bool,
        hasMetric: Bool
    ) -> [String] {
        var missing: [String] = []
        if !hasQuery && !hasMetric {
            missing.append("Select a metric or metric query.")
        }
        if !hasQuery && !hasNonEmptyText(widget.step) {
            missing.append("Set a bucket step divisible by 10s.")
        }
        return missing
    }

    private static func missingScatterReasons(for widget: DashboardWidgetDraft) -> [String] {
        var missing: [String] = []
        if !hasNonEmptyText(widget.xQuery) {
            missing.append("Select an X-axis metric query.")
        }
        if !hasNonEmptyText(widget.yQuery) {
            missing.append("Select a Y-axis metric query.")
        }
        return missing
    }

    private static func missingFunnelReasons(for widget: DashboardWidgetDraft) -> [String] {
        guard widget.steps.count >= 2 else {
            return ["Add at least 2 conversion stages."]
        }
        let hasIncompleteStage = widget.steps.contains { step in
            !hasNonEmptyText(step.label)
                || (!hasNonEmptyText(step.query) && !hasNonEmptyText(step.formula))
        }
        return hasIncompleteStage ? ["Configure label and query or formula for every funnel stage."] : []
    }

    private static func hasNonEmptyText(_ value: String?) -> Bool {
        guard let value else { return false }
        return !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

/// Builds minimal type-specific valid widget drafts when adding widgets from the palette or
/// creating a new section atomically.
public enum DashboardWidgetSeedFactory: Sendable {
    public static let defaultNoteMarkdown = "Add notes here."
    public static let defaultDiagramMermaid = "flowchart LR\n  api[API] --> db[(Database)]\n"
    public static let defaultMeterDenominator: Double = 100

    /// Creates a minimal type-specific seed draft for `widgetType` with optional explicit `span`.
    public static func makeSeed(
        for widgetType: DashboardWidgetType,
        span: Int? = nil,
        id: UUID = UUID()
    ) -> DashboardWidgetDraft {
        let paletteItem = DashboardWidgetPaletteCatalog.item(for: widgetType)
        var rawObject: [String: JSONValue] = [
            "type": .string(widgetType.rawValue),
            "title": .string(paletteItem.title),
        ]
        if let span {
            rawObject["span"] = .integer(Int64(span))
        }

        var denominator: Double?
        var aggregation: MetricAggregation?
        var markdown: String?
        var mermaid: String?

        switch widgetType {
        case .meter:
            denominator = defaultMeterDenominator
            rawObject["of"] = .double(defaultMeterDenominator)
        case .stackedArea, .pie, .treemap, .funnel:
            aggregation = .sum
            rawObject["agg"] = .string(MetricAggregation.sum.rawValue)
        case .stateTimeline:
            return makeStateTimelineSeed(title: paletteItem.title, span: span, id: id, baseRawObject: rawObject)
        case .diagram:
            mermaid = defaultDiagramMermaid
            rawObject["mermaid"] = .string(defaultDiagramMermaid)
        case .statusGrid:
            return makeStatusGridSeed(id: id, title: paletteItem.title, span: span, baseRawObject: rawObject)
        case .calendarHeatmap:
            return makeCalendarHeatmapSeed(id: id, title: paletteItem.title, span: span, baseRawObject: rawObject)
        case .geoMap:
            return makeGeoMapSeed(id: id, title: paletteItem.title, span: span, baseRawObject: rawObject)
        case .note:
            markdown = defaultNoteMarkdown
            rawObject["markdown"] = .string(defaultNoteMarkdown)
        default:
            break
        }

        return DashboardWidgetDraft(
            id: id,
            kind: .known(widgetType),
            title: paletteItem.title,
            span: span,
            aggregation: aggregation,
            of: denominator,
            markdown: markdown,
            mermaid: mermaid,
            rawObject: rawObject
        )
    }

    private static func makeStateTimelineSeed(
        title: String,
        span: Int?,
        id: UUID,
        baseRawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var rawObject = baseRawObject
        let starter = DashboardStateMappingDraft.starterMappings
        rawObject["agg"] = .string(MetricAggregation.last.rawValue)
        rawObject["state_map"] = .array(starter.map { .object($0.compiledRawObject()) })
        return DashboardWidgetDraft(
            id: id,
            kind: .known(.stateTimeline),
            title: title,
            span: span,
            aggregation: .last,
            stateMap: starter,
            rawObject: rawObject
        )
    }

    private static func makeStatusGridSeed(
        id: UUID,
        title: String,
        span: Int?,
        baseRawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var rawObject = baseRawObject
        let starterColourRaw: [String: JSONValue] = [
            "warn_above": .double(80),
            "critical_above": .double(95),
        ]
        let starterColour = DashboardColourThresholdsDraft(
            warnAbove: 80,
            criticalAbove: 95,
            rawObject: starterColourRaw
        )
        rawObject["agg"] = .string(MetricAggregation.last.rawValue)
        rawObject["freshness"] = .string("5m")
        rawObject["status_sort"] = .string(DashboardStatusGridSort.name.rawValue)
        rawObject["colour_by"] = .object(starterColourRaw)
        return DashboardWidgetDraft(
            id: id,
            kind: .known(.statusGrid),
            title: title,
            span: span,
            aggregation: .last,
            colourBy: starterColour,
            freshness: "5m",
            statusSort: .name,
            rawObject: rawObject
        )
    }

    private static func makeCalendarHeatmapSeed(
        id: UUID,
        title: String,
        span: Int?,
        baseRawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var rawObject = baseRawObject
        rawObject["agg"] = .string(MetricAggregation.sum.rawValue)
        rawObject["time_zone"] = .string(DashboardWidget.defaultCalendarHeatmapTimeZone)
        return DashboardWidgetDraft(
            id: id,
            kind: .known(.calendarHeatmap),
            title: title,
            span: span,
            aggregation: .sum,
            timeZone: DashboardWidget.defaultCalendarHeatmapTimeZone,
            rawObject: rawObject
        )
    }

    private static func makeGeoMapSeed(
        id: UUID,
        title: String,
        span: Int?,
        baseRawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var rawObject = baseRawObject
        rawObject["map_scope"] = .string(DashboardGeoMapScope.world.rawValue)
        return DashboardWidgetDraft(
            id: id,
            kind: .known(.geoMap),
            title: title,
            span: span,
            mapScope: .world,
            rawObject: rawObject
        )
    }
}
