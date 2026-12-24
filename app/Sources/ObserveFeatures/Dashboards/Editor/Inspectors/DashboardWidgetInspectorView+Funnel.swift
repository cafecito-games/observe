// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    @ViewBuilder
    internal func funnelSection(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorSectionCard(
            title: "Conversion Funnel",
            subtitle: "Stages evaluate in declared order over one shared time window and cohort."
        ) {
            funnelLayoutControl(widget: widget, allDiagnostics: allDiagnostics)
            funnelStagesEditor(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    @ViewBuilder
    private func funnelLayoutControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Layout",
            hint: "Regular widths support vertical bars or horizontal columns; "
                + "compact widths always stack vertically.",
            isHighlighted: isFocused(.funnelLayout),
            diagnostics: diagnostics(for: .funnelLayout, in: allDiagnostics)
        ) {
            Picker(
                "Funnel Layout",
                selection: Binding(
                    get: { widget.effectiveFunnelLayout },
                    set: { newLayout in
                        mutateWidget { mutation in
                            mutation.setFunnelLayout(newLayout == .vertical ? nil : newLayout)
                        }
                    }
                )
            ) {
                Text("Vertical").tag(DashboardFunnelLayout.vertical)
                Text("Horizontal").tag(DashboardFunnelLayout.horizontal)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Funnel layout")
        }
    }

    @ViewBuilder
    private func funnelStagesEditor(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Ordered Stages",
            hint: "Add 2 to \(DashboardFunnelStep.maxStepsPerWidget) ungrouped additive count stages in flow order.",
            isHighlighted: isFocused(.steps),
            diagnostics: diagnostics(for: .steps, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ForEach(Array(widget.steps.enumerated()), id: \.element.id) { index, step in
                    funnelStepRow(
                        widget: widget,
                        step: step,
                        index: index,
                        totalSteps: widget.steps.count
                    )
                }

                Button {
                    addFunnelStep(to: widget)
                } label: {
                    Label("Add Stage", systemImage: "plus.circle")
                        .font(ObserveTypography.bodySemibold)
                }
                .buttonStyle(.borderless)
                .disabled(widget.steps.count >= DashboardFunnelStep.maxStepsPerWidget)
                .accessibilityLabel("Add funnel stage")
            }
        }
    }

    private func addFunnelStep(to widget: DashboardWidgetDraft) {
        guard widget.steps.count < DashboardFunnelStep.maxStepsPerWidget else { return }
        let nextOrdinal = widget.steps.count + 1
        let defaultQuery = eligibleFunnelQueries.first?.name
        let newStep = DashboardFunnelStepDraft(
            stepID: nil,
            label: "Stage \(nextOrdinal)",
            query: defaultQuery,
            formula: defaultQuery == nil ? "" : nil,
            aggregation: nil
        )
        var updated = widget.steps
        updated.append(newStep)
        mutateWidget { try $0.setSteps(updated) }
    }

    internal var eligibleFunnelQueries: [DashboardNamedQueryDraft] {
        session.draft.queries
            .filter { $0.groupBy.isEmpty && ($0.top ?? 0) == 0 }
            .sorted { $0.name < $1.name }
    }

    internal func updateFunnelStep(
        in widget: DashboardWidgetDraft,
        at index: Int,
        _ mutate: (inout DashboardFunnelStepDraft) -> Void
    ) {
        guard widget.steps.indices.contains(index) else { return }
        var updated = widget.steps
        mutate(&updated[index])
        mutateWidget { try $0.setSteps(updated) }
    }

    internal func moveFunnelStep(in widget: DashboardWidgetDraft, from sourceIndex: Int, to destinationIndex: Int) {
        guard widget.steps.indices.contains(sourceIndex),
            widget.steps.indices.contains(destinationIndex),
            sourceIndex != destinationIndex
        else {
            return
        }
        var updated = widget.steps
        let moved = updated.remove(at: sourceIndex)
        updated.insert(moved, at: destinationIndex)
        mutateWidget { try $0.setSteps(updated) }
    }

    internal func removeFunnelStep(in widget: DashboardWidgetDraft, at index: Int) {
        guard widget.steps.indices.contains(index) else { return }
        var updated = widget.steps
        updated.remove(at: index)
        mutateWidget { try $0.setSteps(updated) }
    }
}
