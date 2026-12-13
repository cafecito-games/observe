// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private enum FunnelStepSourceMode: String, CaseIterable {
        case namedQuery
        case formula
    }

    @ViewBuilder
    internal func funnelStepRow(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int,
        totalSteps: Int
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            funnelStepHeader(widget: widget, step: step, index: index, totalSteps: totalSteps)
            funnelStepLabelAndIDFields(widget: widget, step: step, index: index)
            funnelStepSourceControls(widget: widget, step: step, index: index)
            funnelStepAggregationControl(widget: widget, step: step, index: index)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceControl, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
    }

    private func funnelStepHeader(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int,
        totalSteps: Int
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text("Stage \(index + 1)")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)

            Spacer()

            Button {
                moveFunnelStep(in: widget, from: index, to: index - 1)
            } label: {
                Image(systemName: "arrow.up")
            }
            .buttonStyle(.borderless)
            .disabled(index == 0)
            .accessibilityLabel("Move stage \(index + 1) up")

            Button {
                moveFunnelStep(in: widget, from: index, to: index + 1)
            } label: {
                Image(systemName: "arrow.down")
            }
            .buttonStyle(.borderless)
            .disabled(index + 1 >= totalSteps)
            .accessibilityLabel("Move stage \(index + 1) down")

            Button(role: .destructive) {
                removeFunnelStep(in: widget, at: index)
            } label: {
                Image(systemName: "trash")
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Delete stage \(index + 1) (\(step.label))")
        }
    }

    private func funnelStepLabelAndIDFields(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            TextField(
                "Stage label",
                text: Binding(
                    get: { step.label },
                    set: { newValue in
                        updateFunnelStep(in: widget, at: index) { $0.label = newValue }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .accessibilityLabel("Stage \(index + 1) label")

            TextField(
                "Optional ID",
                text: Binding(
                    get: { step.stepID ?? "" },
                    set: { newValue in
                        updateFunnelStep(in: widget, at: index) {
                            $0.stepID = DashboardEditValidation.normalizeOptionalString(newValue)
                        }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .font(ObserveTypography.code)
            .frame(maxWidth: 140)
            .accessibilityLabel("Stage \(index + 1) identifier")
        }
    }

    @ViewBuilder
    private func funnelStepSourceControls(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int
    ) -> some View {
        let isFormulaMode = step.formula != nil
        Picker(
            "Stage Source",
            selection: Binding<FunnelStepSourceMode>(
                get: { isFormulaMode ? .formula : .namedQuery },
                set: { newMode in
                    switchFunnelStepSourceMode(widget: widget, index: index, to: newMode)
                }
            )
        ) {
            Text("Named Query").tag(FunnelStepSourceMode.namedQuery)
            Text("Formula").tag(FunnelStepSourceMode.formula)
        }
        .pickerStyle(.segmented)
        .accessibilityLabel("Stage \(index + 1) data source mode")

        if isFormulaMode {
            funnelStepFormulaEditor(widget: widget, step: step, index: index)
        } else {
            funnelStepQueryPicker(widget: widget, step: step, index: index)
        }
    }

    private func switchFunnelStepSourceMode(
        widget: DashboardWidgetDraft,
        index: Int,
        to mode: FunnelStepSourceMode
    ) {
        updateFunnelStep(in: widget, at: index) { stage in
            switch mode {
            case .namedQuery:
                stage.formula = nil
                if stage.query == nil {
                    stage.query = eligibleFunnelQueries.first?.name
                }
            case .formula:
                stage.query = nil
                if stage.formula == nil {
                    stage.formula = session.draft.formulas.sorted { $0.name < $1.name }.first?.name ?? ""
                }
            }
        }
    }

    @ViewBuilder
    private func funnelStepQueryPicker(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int
    ) -> some View {
        let queries = eligibleFunnelQueries
        if queries.isEmpty {
            Text("Declare ungrouped queries in the Queries panel to select a stage query.")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
        } else {
            Picker(
                "Query",
                selection: Binding<String>(
                    get: { step.query ?? "" },
                    set: { newQuery in
                        updateFunnelStep(in: widget, at: index) {
                            $0.query = DashboardEditValidation.normalizeOptionalString(newQuery)
                            $0.formula = nil
                        }
                    }
                )
            ) {
                Text("Select query…").tag("")
                ForEach(queries) { query in
                    Text(query.name).tag(query.name)
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Stage \(index + 1) named query")
        }
    }

    @ViewBuilder
    private func funnelStepFormulaEditor(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            TextField(
                "Formula name or expression",
                text: Binding(
                    get: { step.formula ?? "" },
                    set: { newValue in
                        updateFunnelStep(in: widget, at: index) {
                            $0.formula = newValue
                            $0.query = nil
                        }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Stage \(index + 1) formula")

            let namedFormulas = session.draft.formulas.sorted { $0.name < $1.name }
            if !namedFormulas.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: ObserveSpacing.xs) {
                        ForEach(namedFormulas) { namedFormula in
                            Button(namedFormula.name) {
                                updateFunnelStep(in: widget, at: index) {
                                    $0.formula = namedFormula.name
                                    $0.query = nil
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.mini)
                        }
                    }
                }
            }
        }
    }

    private func funnelStepAggregationControl(
        widget: DashboardWidgetDraft,
        step: DashboardFunnelStepDraft,
        index: Int
    ) -> some View {
        Picker(
            "Stage Aggregation",
            selection: Binding<MetricAggregation?>(
                get: { step.aggregation },
                set: { newAgg in
                    updateFunnelStep(in: widget, at: index) { $0.aggregation = newAgg }
                }
            )
        ) {
            Text("Inherit").tag(MetricAggregation?.none)
            ForEach(DashboardInspectorValidation.additiveAggregations, id: \.self) { agg in
                Text(agg.rawValue).tag(MetricAggregation?.some(agg))
            }
        }
        .pickerStyle(.segmented)
        .accessibilityLabel("Stage \(index + 1) additive aggregation override")
    }
}
