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
        .stat, .meter, .timeseries, .bar, .pie, .heatmap, .stackedArea, .stateTimeline,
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
            let prompt =
                (widgetType == .heatmap || widgetType == .stateTimeline)
                ? "Select a metric, metric query, or formula."
                : "Select a metric, named query, or formula."
            missing.append(prompt)
        }
        if metricOnlySourceTypes.contains(widgetType), !hasQuery && !hasMetric {
            missing.append("Select a metric or metric query.")
        }
        if widgetType == .meter, (widget.of ?? 0) <= 0 {
            missing.append("Set a positive target denominator.")
        }
        if widgetType == .serviceGraph, !hasNonEmptyText(widget.project), !hasNonEmptyText(boardProject) {
            missing.append("Set a project on this widget or board.")
        }
        if widgetType == .stateTimeline, widget.stateMap.isEmpty {
            missing.append("Add at least one state mapping.")
        }
        if widgetType == .note, !hasNonEmptyText(widget.markdown) {
            missing.append("Add Markdown text for this note.")
        }
        if widgetType == .diagram, !hasNonEmptyText(widget.mermaid) {
            missing.append("Add Mermaid diagram source.")
        }
        return missing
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
        case .stackedArea, .pie:
            aggregation = .sum
            rawObject["agg"] = .string(MetricAggregation.sum.rawValue)
        case .stateTimeline:
            return makeStateTimelineSeed(title: paletteItem.title, span: span, id: id, baseRawObject: rawObject)
        case .diagram:
            mermaid = defaultDiagramMermaid
            rawObject["mermaid"] = .string(defaultDiagramMermaid)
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
}
