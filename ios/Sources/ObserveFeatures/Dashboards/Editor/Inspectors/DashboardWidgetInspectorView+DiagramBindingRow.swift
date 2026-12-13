// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func diagramBindingRow(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int,
        targetInventory: DashboardMermaidTargetInventory
    ) -> some View {
        let isFormulaMode = binding.formula != nil
        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            bindingRowHeader(widget: widget, index: index)
            targetSelector(
                widget: widget,
                binding: binding,
                index: index,
                targetInventory: targetInventory
            )
            sourceModeAndValueEditor(
                widget: widget,
                binding: binding,
                index: index,
                isFormulaMode: isFormulaMode
            )
            bindingMetadataFields(
                widget: widget,
                binding: binding,
                index: index,
                isFormulaMode: isFormulaMode
            )
            bindingThresholdFields(widget: widget, binding: binding, index: index)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
    }

    private func bindingRowHeader(widget: DashboardWidgetDraft, index: Int) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text("Binding \(index + 1)")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer()
            if index > 0 {
                Button {
                    moveDiagramBinding(in: widget, from: index, to: index - 1)
                } label: {
                    Image(systemName: "arrow.up")
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Move binding \(index + 1) up")
            }
            if index + 1 < widget.bindings.count {
                Button {
                    moveDiagramBinding(in: widget, from: index, to: index + 1)
                } label: {
                    Image(systemName: "arrow.down")
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Move binding \(index + 1) down")
            }
            Button(role: .destructive) {
                removeDiagramBinding(in: widget, at: index)
            } label: {
                Image(systemName: "trash")
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Remove binding \(index + 1)")
        }
    }

    @ViewBuilder
    private func targetSelector(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int,
        targetInventory: DashboardMermaidTargetInventory
    ) -> some View {
        let availableTargets = targetInventory.bindable
        let selection = Binding(
            get: { binding.target },
            set: { newTarget in
                updateDiagramBinding(in: widget, at: index) { $0.target = newTarget }
            }
        )
        if availableTargets.isEmpty {
            TextField("Target ID", text: selection)
                .font(ObserveTypography.code)
                .textFieldStyle(.roundedBorder)
        } else {
            Picker("Target", selection: selection) {
                if !availableTargets.contains(where: { $0.id == binding.target }) {
                    Text(fallbackTargetLabel(for: binding.target, in: targetInventory)).tag(binding.target)
                }
                ForEach(availableTargets, id: \.id) { target in
                    Text("\(target.id) (\(target.kind.rawValue))").tag(target.id)
                }
            }
            .pickerStyle(.menu)
        }
    }

    private func fallbackTargetLabel(
        for target: String,
        in targetInventory: DashboardMermaidTargetInventory
    ) -> String {
        if target.isEmpty {
            return "Select target"
        }
        if targetInventory.isAmbiguous(target) != nil {
            return "\(target) (ambiguous)"
        }
        return "\(target) (missing)"
    }

    @ViewBuilder
    private func sourceModeAndValueEditor(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int,
        isFormulaMode: Bool
    ) -> some View {
        Picker(
            "Source",
            selection: Binding<Bool>(
                get: { isFormulaMode },
                set: { useFormula in
                    switchBindingSourceMode(in: widget, at: index, useFormula: useFormula)
                }
            )
        ) {
            Text("Query").tag(false)
            Text("Formula").tag(true)
        }
        .pickerStyle(.segmented)

        if isFormulaMode {
            TextField(
                "Named formula or expression",
                text: Binding(
                    get: { binding.formula ?? "" },
                    set: { newFormula in
                        updateDiagramBinding(in: widget, at: index) {
                            $0.formula = newFormula
                        }
                    }
                )
            )
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .textFieldStyle(.roundedBorder)
        } else {
            bindingQueryPicker(widget: widget, binding: binding, index: index)
        }
    }

    private func switchBindingSourceMode(
        in widget: DashboardWidgetDraft,
        at index: Int,
        useFormula: Bool
    ) {
        let availableFormulas = session.draft.formulas.map(\.name)
        let availableQueries = session.draft.queries.map(\.name)
        updateDiagramBinding(in: widget, at: index) { draft in
            DashboardDiagramBindingModeEditor.switchSourceMode(
                &draft,
                toFormula: useFormula,
                availableFormulas: availableFormulas,
                availableQueries: availableQueries
            )
        }
    }

    private func bindingQueryPicker(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int
    ) -> some View {
        Picker(
            "Query",
            selection: Binding(
                get: { binding.query ?? "" },
                set: { newQuery in
                    updateDiagramBinding(in: widget, at: index) {
                        $0.query = newQuery.isEmpty ? nil : newQuery
                    }
                }
            )
        ) {
            Text("Select query").tag("")
            ForEach(session.draft.queries.sorted(by: { $0.name < $1.name }), id: \.id) { query in
                Text(query.name).tag(query.name)
            }
        }
        .pickerStyle(.menu)
    }

    @ViewBuilder
    private func bindingMetadataFields(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int,
        isFormulaMode: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            TextField(
                "Label",
                text: Binding(
                    get: { binding.label ?? "" },
                    set: { newLabel in
                        updateDiagramBinding(in: widget, at: index) {
                            $0.label = newLabel.isEmpty ? nil : newLabel
                        }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)

            TextField(
                "Unit",
                text: Binding(
                    get: { binding.unit ?? "" },
                    set: { newUnit in
                        updateDiagramBinding(in: widget, at: index) {
                            $0.unit = newUnit.isEmpty ? nil : newUnit
                        }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .frame(maxWidth: 90)
        }

        bindingAggregationPickers(
            widget: widget,
            binding: binding,
            index: index,
            isFormulaMode: isFormulaMode
        )
    }

    private func bindingAggregationPickers(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int,
        isFormulaMode: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Picker(
                "Agg",
                selection: Binding<MetricAggregation?>(
                    get: { binding.aggregation },
                    set: { newAgg in
                        updateDiagramBinding(in: widget, at: index) { $0.aggregation = newAgg }
                    }
                )
            ) {
                Text("Default").tag(MetricAggregation?.none)
                ForEach(DashboardInspectorValidation.canonicalMetricAggregations, id: \.self) { agg in
                    Text(agg.rawValue).tag(Optional(agg))
                }
            }
            .pickerStyle(.menu)

            if isFormulaMode {
                Picker(
                    "Order",
                    selection: Binding<DashboardAggregationOrder?>(
                        get: { binding.aggregationOrder },
                        set: { newOrder in
                            updateDiagramBinding(in: widget, at: index) { $0.aggregationOrder = newOrder }
                        }
                    )
                ) {
                    Text("Before").tag(DashboardAggregationOrder?.none)
                    Text("Before (explicit)").tag(Optional(DashboardAggregationOrder.before))
                    Text("After").tag(Optional(DashboardAggregationOrder.after))
                }
                .pickerStyle(.menu)
            }
        }
    }

    @ViewBuilder
    private func bindingThresholdFields(
        widget: DashboardWidgetDraft,
        binding: DashboardDiagramBindingDraft,
        index: Int
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            optionalDoubleField(placeholder: "Warn >=", value: binding.warnAbove) { value in
                updateDiagramBinding(in: widget, at: index) { $0.warnAbove = value }
            }
            optionalDoubleField(placeholder: "Crit >=", value: binding.criticalAbove) { value in
                updateDiagramBinding(in: widget, at: index) { $0.criticalAbove = value }
            }
        }
        HStack(spacing: ObserveSpacing.xs) {
            optionalDoubleField(placeholder: "Warn <=", value: binding.warnBelow) { value in
                updateDiagramBinding(in: widget, at: index) { $0.warnBelow = value }
            }
            optionalDoubleField(placeholder: "Crit <=", value: binding.criticalBelow) { value in
                updateDiagramBinding(in: widget, at: index) { $0.criticalBelow = value }
            }
        }
    }

    private func optionalDoubleField(
        placeholder: String,
        value: Double?,
        onChange: @escaping (Double?) -> Void
    ) -> some View {
        TextField(
            placeholder,
            text: Binding(
                get: { value.map { String($0) } ?? "" },
                set: { raw in
                    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                    if trimmed.isEmpty {
                        onChange(nil)
                    } else if let parsed = Double(trimmed), parsed.isFinite {
                        onChange(parsed)
                    }
                }
            )
        )
        .font(ObserveTypography.codeCompact)
        .textFieldStyle(.roundedBorder)
    }
}
