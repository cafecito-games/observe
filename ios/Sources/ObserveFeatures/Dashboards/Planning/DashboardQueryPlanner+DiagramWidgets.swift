// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Shared diagram syntax availability registry consumed by query planning, local validation,
/// and the diagram renderer dispatcher.
public enum DashboardDiagramSyntaxSupport: Sendable {
    /// Mermaid syntax families currently enabled for diagram widgets.
    public static let enabledSyntaxes: Set<DashboardMermaidSyntax> = [
        .flowchart,
        .architecture,
        .sequence,
        .state,
    ]

    /// Reports whether `syntax` is enabled for rendering and validation.
    public static func isEnabled(_ syntax: DashboardMermaidSyntax) -> Bool {
        enabledSyntaxes.contains(syntax)
    }

    /// Reports whether `target` matches a non-bindable structural element in a parsed state diagram
    /// (`[*]`, start/end/fork/join/choice pseudostates, concurrency regions, or floating notes).
    public static func isStructuralStateDiagramTarget(
        _ target: String,
        in model: DashboardMermaidStateModel?
    ) -> Bool {
        if target == "[*]" {
            return true
        }
        guard let model else {
            return false
        }
        for state in model.states where state.id == target {
            switch state.kind {
            case .start, .end, .fork, .join, .choice:
                return true
            case .plain, .composite:
                break
            }
        }
        if model.regions.contains(where: { $0.id == target }) {
            return true
        }
        if model.notes.contains(where: { $0.floating && $0.target == target }) {
            return true
        }
        return false
    }
}

extension DashboardQueryPlanner {
    private struct DiagramBindingDuplicateKey: Hashable {
        let target: String
        let query: String?
        let formula: String?
        let aggregation: MetricAggregation?
        let aggregationOrder: DashboardAggregationOrder?
    }

    internal static func compileDiagramWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateDiagramWidgetOptions(widget)

        let rawMermaid = widget.mermaid ?? ""
        guard !rawMermaid.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw .invalidWidgetConfiguration(reason: "diagram widget requires non-empty mermaid source")
        }

        let parsedDocument: DashboardMermaidDocument
        do {
            parsedDocument = try DashboardMermaidParser.parse(rawMermaid)
        } catch {
            throw .invalidWidgetConfiguration(reason: error.localizedDescription)
        }

        guard DashboardDiagramSyntaxSupport.isEnabled(parsedDocument.syntax) else {
            throw .invalidWidgetConfiguration(
                reason: "mermaid syntax '\(parsedDocument.syntax.rawValue)' is not supported in diagram widgets yet"
            )
        }

        if widget.bindings.isEmpty {
            return .noRequest
        }

        guard widget.bindings.count <= DashboardDiagramBinding.maxBindingsPerWidget else {
            throw .invalidWidgetConfiguration(
                reason: "diagram widget exceeds maximum of \(DashboardDiagramBinding.maxBindingsPerWidget) bindings"
            )
        }

        var targetCounts: [String: Int] = [:]
        var seenKeys: Set<DiagramBindingDuplicateKey> = []
        var compiledBindings: [DashboardDiagramBindingExecution] = []
        compiledBindings.reserveCapacity(widget.bindings.count)

        for (index, binding) in widget.bindings.enumerated() {
            try validateDiagramBindingStructure(
                binding,
                index: index,
                document: parsedDocument,
                targetCounts: &targetCounts,
                seenKeys: &seenKeys
            )
            let compiled = try compileSingleDiagramBinding(
                binding,
                index: index,
                widget: widget,
                context: context
            )
            compiledBindings.append(compiled)
        }

        return .executable(
            DashboardWidgetExecution(
                primaryRequest: compiledBindings[0].primaryRequest,
                diagramBindings: compiledBindings
            )
        )
    }

    private static func validateDiagramWidgetOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "diagram")
        if widget.unit != nil {
            throw .invalidWidgetConfiguration(
                reason: "diagram widget does not accept top-level unit; set unit on bindings[i].unit instead"
            )
        }
        if widget.colourBy != nil {
            throw .invalidWidgetConfiguration(
                reason: "diagram widget does not accept top-level colour_by; set thresholds on individual bindings"
            )
        }
        for (field, isSet) in disallowedDiagramOptions(for: widget) where isSet {
            throw .invalidWidgetConfiguration(reason: "diagram widget does not accept \(field)")
        }
    }

    private static func disallowedDiagramOptions(for widget: DashboardWidget) -> [(String, Bool)] {
        disallowedDiagramChartOptions(for: widget) + disallowedDiagramFilterOptions(for: widget)
    }

    private static func disallowedDiagramChartOptions(for widget: DashboardWidget) -> [(String, Bool)] {
        [
            ("markdown", widget.markdown != nil),
            ("of", widget.of != nil),
            ("style", widget.style != nil),
            ("stack_mode", widget.stackMode != nil),
            ("orientation", widget.orientation != nil),
            ("bar_mode", widget.barMode != nil),
            ("category_by", widget.categoryBy != nil),
            ("series_by", widget.seriesBy != nil),
            ("histogram_mode", widget.histogramMode != nil),
            ("pie_style", widget.pieStyle != nil),
            ("show_total", widget.showTotal),
            ("pie_labels", widget.pieLabels != nil),
            ("treemap_labels", widget.treemapLabels != nil),
            ("treemap_colour", widget.treemapColour != nil),
            ("state_map", !widget.stateMap.isEmpty),
            ("x_query", widget.xQuery != nil),
            ("y_query", widget.yQuery != nil),
            ("x_label", widget.xLabel != nil),
            ("y_label", widget.yLabel != nil),
            ("x_unit", widget.xUnit != nil),
            ("y_unit", widget.yUnit != nil),
            ("max_points", widget.maxPoints != nil),
            ("steps", !widget.steps.isEmpty),
            ("funnel_layout", widget.funnelLayout != nil),
            ("heatmap_mode", widget.heatmapMode != nil),
            ("time_zone", !(widget.timeZone?.isEmpty ?? true)),
            ("week_start", widget.weekStart != nil),
            ("colour_scale", widget.colourScale != nil),
            ("freshness", !(widget.freshness?.isEmpty ?? true)),
            ("status_sort", widget.statusSort != nil),
            ("tile_values", widget.tileValues),
            ("map_scope", widget.mapScope != nil),
            ("region_dimension", widget.regionDimension != nil),
        ]
    }

    private static func disallowedDiagramFilterOptions(for widget: DashboardWidget) -> [(String, Bool)] {
        [
            ("compare", widget.compare != nil),
            ("compare_offset", !(widget.compareOffset?.isEmpty ?? true)),
            ("compare_display", widget.compareDisplay != nil),
            ("trend_polarity", widget.trendPolarity != nil),
            ("target", widget.target != nil),
            ("sparkline", widget.sparkline),
            ("threshold", widget.threshold != nil),
            ("agg", widget.aggregation != nil),
            ("group_by", !widget.groupBy.isEmpty),
            ("top", widget.top != nil),
            ("ruleset", widget.ruleset != nil),
            ("states", !widget.states.isEmpty),
            ("levels", !widget.levels.isEmpty),
            ("q", widget.search != nil),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", widget.service != nil),
            ("op", widget.operation != nil),
            ("name", widget.name != nil),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", widget.release != nil),
            ("env", widget.environment != nil),
            ("limit", widget.limit != nil),
        ]
    }

    private static func validateDiagramBindingStructure(
        _ binding: DashboardDiagramBinding,
        index: Int,
        document: DashboardMermaidDocument,
        targetCounts: inout [String: Int],
        seenKeys: inout Set<DiagramBindingDuplicateKey>
    ) throws(DashboardPlanningError) {
        try validateDiagramBindingTarget(
            binding.target,
            index: index,
            document: document,
            targetCounts: &targetCounts
        )

        let hasQuery = !(binding.query?.isEmpty ?? true)
        let hasFormula = !(binding.formula?.isEmpty ?? true)
        guard hasQuery != hasFormula else {
            let reason =
                hasQuery
                ? "bindings[\(index)] cannot specify both query and formula"
                : "bindings[\(index)] must specify either query or formula"
            throw .invalidWidgetConfiguration(reason: reason)
        }
        if binding.aggregationOrder != nil && !hasFormula {
            throw .invalidWidgetConfiguration(
                reason: "bindings[\(index)].agg_order only applies to a binding with a formula"
            )
        }

        try validateDiagramBindingThresholds(binding, index: index)

        let normalizedOrder: DashboardAggregationOrder? = hasFormula ? binding.effectiveAggregationOrder : nil
        let duplicateKey = DiagramBindingDuplicateKey(
            target: binding.target,
            query: binding.query,
            formula: binding.formula,
            aggregation: binding.aggregation,
            aggregationOrder: normalizedOrder
        )
        guard seenKeys.insert(duplicateKey).inserted else {
            throw .invalidWidgetConfiguration(
                reason: "bindings[\(index)] duplicates another binding for target '\(binding.target)'"
            )
        }
    }

    private static func validateDiagramBindingTarget(
        _ target: String,
        index: Int,
        document: DashboardMermaidDocument,
        targetCounts: inout [String: Int]
    ) throws(DashboardPlanningError) {
        let trimmedTarget = target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTarget.isEmpty else {
            throw .invalidWidgetConfiguration(reason: "bindings[\(index)].target is required")
        }
        guard target == trimmedTarget else {
            throw .invalidWidgetConfiguration(
                reason: "bindings[\(index)].target '\(target)' does not match any bindable element"
            )
        }
        if let ambiguous = document.targets.isAmbiguous(target) {
            throw ambiguousDiagramTargetError(target, ambiguous: ambiguous, index: index, syntax: document.syntax)
        }
        if document.architecture?.junctions.contains(where: { $0.id == target }) == true {
            throw .invalidWidgetConfiguration(
                reason:
                    "bindings[\(index)].target '\(target)' is a junction, "
                    + "which is structural only and cannot be bound"
            )
        }
        if document.targets.lookup(target) == nil {
            throw unmatchedDiagramTargetError(target, index: index, document: document)
        }
        let nextCount = (targetCounts[target] ?? 0) + 1
        targetCounts[target] = nextCount
        guard nextCount <= DashboardDiagramBinding.maxBindingsPerTarget else {
            throw .invalidWidgetConfiguration(
                reason: "target '\(target)' exceeds maximum of "
                    + "\(DashboardDiagramBinding.maxBindingsPerTarget) bindings per target"
            )
        }
    }

    private static func ambiguousDiagramTargetError(
        _ target: String,
        ambiguous: DashboardMermaidAmbiguousTarget,
        index: Int,
        syntax: DashboardMermaidSyntax
    ) -> DashboardPlanningError {
        if syntax == .state {
            return .invalidWidgetConfiguration(
                reason: "bindings[\(index)].target '\(target)' matches \(ambiguous.spans.count) "
                    + "ambiguous transitions; give each parallel transition a distinct label"
            )
        }
        if ambiguous.kind == .connection {
            return .invalidWidgetConfiguration(
                reason: "bindings[\(index)].target '\(target)' matches multiple connections and is ambiguous"
            )
        }
        return .invalidWidgetConfiguration(
            reason: "bindings[\(index)].target '\(target)' is ambiguous in diagram"
        )
    }

    private static func unmatchedDiagramTargetError(
        _ target: String,
        index: Int,
        document: DashboardMermaidDocument
    ) -> DashboardPlanningError {
        if document.syntax == .state {
            if DashboardDiagramSyntaxSupport.isStructuralStateDiagramTarget(target, in: document.state) {
                return .invalidWidgetConfiguration(
                    reason: "bindings[\(index)].target '\(target)' is a structural state diagram "
                        + "element and cannot be bound"
                )
            }
            return .invalidWidgetConfiguration(
                reason: "bindings[\(index)].target '\(target)' does not match any bindable state "
                    + "or transition in diagram"
            )
        }
        return .invalidWidgetConfiguration(
            reason: "bindings[\(index)].target '\(target)' does not match any bindable element"
        )
    }

    private static func validateDiagramBindingThresholds(
        _ binding: DashboardDiagramBinding,
        index: Int
    ) throws(DashboardPlanningError) {
        let entries: [(String, Double?)] = [
            ("bindings[\(index)].warn_above", binding.warnAbove),
            ("bindings[\(index)].critical_above", binding.criticalAbove),
            ("bindings[\(index)].warn_below", binding.warnBelow),
            ("bindings[\(index)].critical_below", binding.criticalBelow),
        ]
        for (field, value) in entries {
            if let value, !value.isFinite {
                throw .invalidNumericField(field: field, reason: "must be a finite number")
            }
        }
        if let warnAbove = binding.warnAbove, let criticalAbove = binding.criticalAbove, criticalAbove < warnAbove {
            throw .invalidWidgetConfiguration(
                reason: "bindings[\(index)]: critical_above must be greater than or equal to warn_above"
            )
        }
        if let warnBelow = binding.warnBelow, let criticalBelow = binding.criticalBelow, criticalBelow > warnBelow {
            throw .invalidWidgetConfiguration(
                reason: "bindings[\(index)]: critical_below must be less than or equal to warn_below"
            )
        }
    }
}
