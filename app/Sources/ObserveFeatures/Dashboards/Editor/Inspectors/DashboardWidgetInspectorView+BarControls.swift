// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func effectiveAggregationChoices(
        for widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor
    ) -> [MetricAggregation] {
        let isStackedBar = widget.kind.knownType == .bar && widget.effectiveBarMode.isStacked
        if descriptor.aggregationPolicy == .additiveOnly || isStackedBar {
            return DashboardInspectorValidation.additiveAggregations
        }
        return descriptor.aggregationPolicy.allowedSingleAggregations
    }

    internal func effectiveAggregationHint(
        for widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor
    ) -> String? {
        if widget.kind.knownType == .bar && widget.effectiveBarMode.isStacked {
            return "Stacked bars allow additive aggregations only (sum, count, rate)."
        }
        if descriptor.aggregationPolicy == .additiveOnly {
            return "\(descriptor.displayName) allows additive aggregations only (sum, count, rate)."
        }
        return nil
    }

    @ViewBuilder
    internal func colourThresholdsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let isMultiSeriesBar = widget.kind.knownType == .bar && widget.effectiveBarMode.isMultiSeries
        if !isMultiSeriesBar || widget.colourBy != nil {
            DashboardInspectorFieldRow(
                label: "Colour Thresholds",
                hint: isMultiSeriesBar
                    ? "Colour thresholds only apply to ranked bars; remove them for grouped or stacked bars."
                    : nil,
                isHighlighted: isFocused(.colourBy),
                diagnostics: diagnostics(for: .colourBy, in: allDiagnostics)
            ) {
                DashboardInspectorColourThresholdsEditor(
                    thresholds: widget.colourBy,
                    onUpdate: { updated in mutateWidget { try $0.setColourBy(updated) } },
                    onValidationStateChanged: { setUncommittedError($0, for: "colour_by") }
                )
            }
        }
    }

    @ViewBuilder
    internal func barLayoutControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.orientation) {
            barOrientationControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.barMode) {
            barModeControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        let showDimensionKeys =
            widget.effectiveBarMode.isMultiSeries || widget.categoryBy != nil || widget.seriesBy != nil
        if showDimensionKeys {
            let candidates = availableBarDimensions(for: widget)
            if allowedFields.contains(.categoryBy) {
                barDimensionKeyControl(
                    BarDimensionKeyControlConfig(
                        field: .categoryBy,
                        label: "Category Key",
                        placeholder: candidates.first ?? "e.g. service",
                        value: widget.categoryBy,
                        candidates: candidates,
                        onCommit: { newKey in mutateWidget { $0.setCategoryBy(newKey) } }
                    ),
                    allDiagnostics: allDiagnostics
                )
            }
            if allowedFields.contains(.seriesBy) {
                barDimensionKeyControl(
                    BarDimensionKeyControlConfig(
                        field: .seriesBy,
                        label: "Series Key",
                        placeholder: candidates.dropFirst().first ?? "e.g. status_class",
                        value: widget.seriesBy,
                        candidates: candidates,
                        onCommit: { newKey in mutateWidget { $0.setSeriesBy(newKey) } }
                    ),
                    allDiagnostics: allDiagnostics
                )
            }
        }
    }

    private func barOrientationControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Orientation",
            hint: "Draw bars horizontally (default) or vertically.",
            isHighlighted: isFocused(.orientation),
            diagnostics: diagnostics(for: .orientation, in: allDiagnostics)
        ) {
            Picker(
                "Orientation",
                selection: Binding(
                    get: { widget.orientation ?? .horizontal },
                    set: { newOrientation in mutateWidget { $0.setOrientation(newOrientation) } }
                )
            ) {
                Text("Horizontal").tag(DashboardBarOrientation.horizontal)
                Text("Vertical").tag(DashboardBarOrientation.vertical)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Bar orientation")
        }
    }

    private func barModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Bar Mode",
            hint: barModeHint(for: widget.effectiveBarMode),
            isHighlighted: isFocused(.barMode),
            diagnostics: diagnostics(for: .barMode, in: allDiagnostics)
        ) {
            Picker(
                "Bar Mode",
                selection: Binding(
                    get: { widget.barMode ?? .ranked },
                    set: { newMode in mutateWidget { $0.setBarMode(newMode) } }
                )
            ) {
                Text("Ranked").tag(DashboardBarMode.ranked)
                Text("Grouped").tag(DashboardBarMode.grouped)
                Text("Stacked").tag(DashboardBarMode.stacked)
                Text("100% Stacked").tag(DashboardBarMode.stackedPercent)
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Bar layout mode")
        }
    }

    private struct BarDimensionKeyControlConfig {
        let field: DashboardWidgetField
        let label: String
        let placeholder: String
        let value: String?
        let candidates: [String]
        let onCommit: (String?) -> Void
    }

    private func barDimensionKeyControl(
        _ config: BarDimensionKeyControlConfig,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: config.label,
            hint: "Dimension from group_by (leave both blank on non-formula queries to use group_by order).",
            isHighlighted: isFocused(config.field),
            diagnostics: diagnostics(for: config.field, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                TextField(
                    config.placeholder,
                    text: Binding(
                        get: { config.value ?? "" },
                        set: { newValue in config.onCommit(newValue) }
                    )
                )
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel(config.label)

                if !config.candidates.isEmpty {
                    HStack(spacing: ObserveSpacing.xs) {
                        ForEach(config.candidates, id: \.self) { dimension in
                            let isSelected = config.value == dimension
                            Button(dimension) {
                                config.onCommit(isSelected ? nil : dimension)
                            }
                            .font(ObserveTypography.codeCompact)
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xxs)
                            .background(
                                isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                                in: Capsule()
                            )
                            .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                            .buttonStyle(.plain)
                            .accessibilityLabel("Select \(dimension) for \(config.label)")
                        }
                    }
                }
            }
        }
    }

    private func availableBarDimensions(for widget: DashboardWidgetDraft) -> [String] {
        if !widget.groupBy.isEmpty {
            return widget.groupBy
        }
        if let queryName = widget.query {
            let namedQuery = session.draft.queries.first { $0.name == queryName }
            if let groupBy = namedQuery?.groupBy, !groupBy.isEmpty {
                return groupBy
            }
        }
        if let formulaText = widget.formula, !formulaText.isEmpty {
            let referenceIndex = DashboardInspectorReferenceIndex(draft: session.draft)
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafQuery = session.draft.queries.first { $0.name == leafName }
                if let groupBy = leafQuery?.groupBy, !groupBy.isEmpty {
                    return groupBy
                }
            }
        }
        return []
    }

    private func barModeHint(for mode: DashboardBarMode) -> String {
        switch mode {
        case .ranked:
            return "Single-series ranked bars supporting colour thresholds."
        case .grouped:
            return "Side-by-side bars per category; requires two group_by dimensions."
        case .stacked:
            return "Additive stacked totals per category; requires two group_by dimensions and sum, count, or rate."
        case .stackedPercent:
            return "100% normalized shares per category; requires two group_by dimensions and sum, count, or rate."
        }
    }
}
