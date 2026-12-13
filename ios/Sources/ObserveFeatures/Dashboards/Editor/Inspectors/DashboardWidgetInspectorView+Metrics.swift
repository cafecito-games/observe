// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private static let metricChartFields: Set<DashboardWidgetField> = [
        .aggregation, .aggregationOrder, .aggregations, .step, .groupBy, .top,
        .whereFilters, .unit, .compare, .sparkline, .colourBy, .threshold, .of, .style,
    ]

    internal func hasAnyMetricOrChartControl(in allowedFields: Set<DashboardWidgetField>) -> Bool {
        !allowedFields.isDisjoint(with: Self.metricChartFields)
    }

    @ViewBuilder
    internal func metricAndChartSection(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorSectionCard(
            title: "Query & Visualization",
            subtitle: "Only options valid for \(descriptor.displayName) are shown."
        ) {
            aggregationControls(
                widget: widget,
                descriptor: descriptor,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            queryModifierControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            displayAndThresholdControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
        }
    }

    @ViewBuilder
    private func aggregationControls(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.of) {
            meterDenominatorControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.style) {
            meterStyleControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.aggregation) {
            singleAggregationControl(widget: widget, descriptor: descriptor, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.aggregationOrder) {
            aggregationOrderControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.aggregations) {
            quantileAggregationsControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    @ViewBuilder
    private func queryModifierControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.step) {
            stepField(allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.whereFilters) {
            DashboardInspectorFieldRow(
                label: "Where Filters",
                isHighlighted: isFocused(.whereFilters),
                diagnostics: diagnostics(for: .whereFilters, in: allDiagnostics)
            ) {
                DashboardInspectorKeyValueEditor(label: "where", filters: widget.whereFilters) { updated in
                    mutateWidget { $0.setWhereFilters(updated) }
                }
            }
        }
        if allowedFields.contains(.groupBy) {
            DashboardInspectorFieldRow(
                label: "Group By",
                isHighlighted: isFocused(.groupBy),
                diagnostics: diagnostics(for: .groupBy, in: allDiagnostics)
            ) {
                DashboardInspectorTokenListControl(
                    label: "Group By",
                    addPlaceholder: "Add dimension",
                    items: widget.groupBy
                ) { updated in
                    mutateWidget { $0.setGroupBy(updated) }
                }
            }
        }
        if allowedFields.contains(.top) {
            DashboardInspectorFieldRow(
                label: "Top N Series",
                isHighlighted: isFocused(.top),
                diagnostics: diagnostics(for: .top, in: allDiagnostics)
            ) {
                DashboardInspectorNonNegativeIntField(
                    label: "Top N",
                    placeholder: "Unlimited",
                    value: widget.top,
                    onCommit: { newTop in mutateWidget { try $0.setTop(newTop) } },
                    onValidationStateChanged: { setUncommittedError($0, for: "top") }
                )
            }
        }
    }

    private func stepField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Bucket Step",
            hint: "Positive duration (for example, 1m).",
            isHighlighted: isFocused(.step),
            diagnostics: diagnostics(for: .step, in: allDiagnostics)
                + (stepError.map { [DashboardInspectorDiagnostic(field: "step", message: $0)] } ?? [])
        ) {
            TextField("Auto step", text: $stepDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Bucket step")
                .onChange(of: stepDraft) { _, newValue in commitStep(newValue) }
        }
    }

    @ViewBuilder
    private func displayAndThresholdControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        displayToggleControls(
            widget: widget,
            allowedFields: allowedFields,
            allDiagnostics: allDiagnostics
        )
        thresholdControls(
            widget: widget,
            allowedFields: allowedFields,
            allDiagnostics: allDiagnostics
        )
    }

    @ViewBuilder
    private func displayToggleControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.unit) {
            unitField(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.compare) {
            DashboardInspectorFieldRow(
                label: "Comparison",
                isHighlighted: isFocused(.compare),
                diagnostics: diagnostics(for: .compare, in: allDiagnostics)
            ) {
                Toggle(
                    "Compare to previous window",
                    isOn: Binding(
                        get: { widget.compare == .previousWindow },
                        set: { enabled in mutateWidget { $0.setCompare(enabled ? .previousWindow : nil) } }
                    )
                )
                .font(ObserveTypography.body)
            }
        }
        if allowedFields.contains(.sparkline) {
            DashboardInspectorFieldRow(
                label: "Trend Sparkline",
                isHighlighted: isFocused(.sparkline),
                diagnostics: diagnostics(for: .sparkline, in: allDiagnostics)
            ) {
                Toggle(
                    "Show sparkline",
                    isOn: Binding(
                        get: { widget.sparkline },
                        set: { enabled in mutateWidget { $0.setSparkline(enabled) } }
                    )
                )
                .font(ObserveTypography.body)
            }
        }
    }

    private func unitField(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Unit",
            hint: "Optional display unit (e.g. ms, %, req/s).",
            isHighlighted: isFocused(.unit),
            diagnostics: diagnostics(for: .unit, in: allDiagnostics)
        ) {
            TextField(
                "e.g. ms",
                text: Binding(
                    get: { widget.unit ?? "" },
                    set: { newUnit in mutateWidget { $0.setUnit(newUnit) } }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Display unit")
        }
    }

    @ViewBuilder
    private func thresholdControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.colourBy) {
            DashboardInspectorFieldRow(
                label: "Colour Thresholds",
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
        if allowedFields.contains(.threshold) {
            DashboardInspectorFieldRow(
                label: "Reference Threshold",
                isHighlighted: isFocused(.threshold),
                diagnostics: diagnostics(for: .threshold, in: allDiagnostics)
            ) {
                DashboardInspectorThresholdRuleEditor(
                    threshold: widget.threshold,
                    onUpdate: { updated in mutateWidget { try $0.setThreshold(updated) } },
                    onValidationStateChanged: { setUncommittedError($0, for: "threshold") }
                )
            }
        }
    }

    private func meterDenominatorControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Budget / Target (of)",
            hint: "Required positive finite denominator for meter progress.",
            isHighlighted: isFocused(.of),
            diagnostics: diagnostics(for: .of, in: allDiagnostics)
        ) {
            DashboardInspectorFiniteDoubleField(
                label: "Budget / Target (of)",
                placeholder: "e.g. 100",
                value: widget.of,
                requirePositive: true,
                onCommit: { newOf in mutateWidget { try $0.setOf(newOf) } },
                onValidationStateChanged: { setUncommittedError($0, for: "of") }
            )
        }
    }

    private func meterStyleControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Style",
            hint: "Render meter progress as a linear bar (default) or radial gauge.",
            isHighlighted: isFocused(.style),
            diagnostics: diagnostics(for: .style, in: allDiagnostics)
        ) {
            Picker(
                "Style",
                selection: Binding(
                    get: { widget.style ?? .linear },
                    set: { newStyle in mutateWidget { $0.setStyle(newStyle) } }
                )
            ) {
                Text("Linear").tag(DashboardMeterStyle.linear)
                Text("Radial").tag(DashboardMeterStyle.radial)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Meter style")
        }
    }

    private func singleAggregationControl(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let choices = descriptor.aggregationPolicy.allowedSingleAggregations
        return DashboardInspectorFieldRow(
            label: "Aggregation",
            hint: descriptor.aggregationPolicy == .additiveOnly
                ? "Stacked area allows additive aggregations only (sum, count, rate)."
                : nil,
            isHighlighted: isFocused(.aggregation),
            diagnostics: diagnostics(for: .aggregation, in: allDiagnostics)
        ) {
            Picker(
                "Aggregation",
                selection: Binding(
                    get: { widget.aggregation },
                    set: { newAgg in mutateWidget { $0.setAggregation(newAgg) } }
                )
            ) {
                Text("Default").tag(MetricAggregation?.none)
                ForEach(choices, id: \.self) { agg in
                    Text(agg.rawValue).tag(Optional(agg))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Widget aggregation")
        }
    }

    private func aggregationOrderControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Aggregation Order",
            hint: "Aggregate operands before the formula (default) or after.",
            isHighlighted: isFocused(.aggregationOrder),
            diagnostics: diagnostics(for: .aggregationOrder, in: allDiagnostics)
        ) {
            Picker(
                "Aggregation Order",
                selection: Binding(
                    get: { widget.aggregationOrder ?? .before },
                    set: { newOrder in mutateWidget { $0.setAggregationOrder(newOrder) } }
                )
            ) {
                Text("Before formula").tag(DashboardAggregationOrder.before)
                Text("After formula").tag(DashboardAggregationOrder.after)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Aggregation order")
        }
    }

    private func quantileAggregationsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let selected = widget.aggregations
        return DashboardInspectorFieldRow(
            label: "Quantiles (aggs)",
            hint: "Select at least two percentiles (defaults to p50, p90, p99 when empty).",
            isHighlighted: isFocused(.aggregations),
            diagnostics: diagnostics(for: .aggregations, in: allDiagnostics)
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(DashboardInspectorValidation.percentileAggregations, id: \.self) { agg in
                    let isSelected = selected.contains(agg)
                    Button(agg.rawValue) {
                        var next = selected
                        if isSelected { next.removeAll { $0 == agg } } else { next.append(agg) }
                        mutateWidget { $0.setAggregations(next) }
                    }
                    .font(ObserveTypography.codeCompact)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(
                        isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                        in: Capsule()
                    )
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                    .buttonStyle(.plain)
                    .accessibilityLabel("Toggle quantile \(agg.rawValue)")
                }
            }
        }
    }
}
