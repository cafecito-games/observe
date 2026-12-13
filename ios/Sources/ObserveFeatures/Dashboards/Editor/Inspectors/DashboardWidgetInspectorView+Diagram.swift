// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    @ViewBuilder
    internal func diagramSection(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let targetInventory = resolveDiagramTargetInventory(for: widget.mermaid)
        DashboardInspectorSectionCard(title: "Mermaid Diagram") {
            mermaidSourceEditor(widget: widget, allDiagnostics: allDiagnostics)
            diagramBindingsEditor(
                widget: widget,
                targetInventory: targetInventory,
                allDiagnostics: allDiagnostics
            )
        }
    }

    private func resolveDiagramTargetInventory(for rawSource: String?) -> DashboardMermaidTargetInventory {
        guard let source = rawSource,
            !source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            let parsed = try? DashboardMermaidParser.parse(source),
            DashboardDiagramSyntaxSupport.isEnabled(parsed.syntax)
        else {
            return DashboardMermaidTargetInventory()
        }
        return parsed.targets
    }

    @ViewBuilder
    private func mermaidSourceEditor(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Mermaid Source",
            hint: "Use flowchart LR/TD or stateDiagram-v2 syntax. Name flowchart edges with id@--> "
                + "or give parallel state transitions distinct labels to bind metrics stably.",
            isHighlighted: isFocused(.mermaid),
            diagnostics: diagnostics(for: .mermaid, in: allDiagnostics)
        ) {
            TextEditor(
                text: Binding(
                    get: { widget.mermaid ?? "" },
                    set: { newSource in mutateWidget { $0.setMermaid(newSource) } }
                )
            )
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .frame(minHeight: 130)
            .padding(ObserveSpacing.xs)
            .background(
                ObserveColors.surfaceControl,
                in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
            )
            .accessibilityLabel("Mermaid diagram source")
        }
    }

    @ViewBuilder
    private func diagramBindingsEditor(
        widget: DashboardWidgetDraft,
        targetInventory: DashboardMermaidTargetInventory,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Live Bindings",
            hint: "Attach declared queries or formulas to diagram nodes, states, edges, or unique transitions.",
            isHighlighted: isFocused(.bindings),
            diagnostics: diagnostics(for: .bindings, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                if !targetInventory.ambiguous.isEmpty {
                    ambiguousTargetsAdvisory(targetInventory.ambiguous)
                }

                ForEach(Array(widget.bindings.enumerated()), id: \.element.id) { index, binding in
                    diagramBindingRow(
                        widget: widget,
                        binding: binding,
                        index: index,
                        targetInventory: targetInventory
                    )
                }

                Button {
                    addDiagramBinding(to: widget, availableTargets: targetInventory.bindable)
                } label: {
                    Label("Add Binding", systemImage: "plus.circle")
                        .font(ObserveTypography.bodySemibold)
                }
                .buttonStyle(.borderless)
                .disabled(widget.bindings.count >= DashboardDiagramBinding.maxBindingsPerWidget)
                .accessibilityLabel("Add diagram binding")
            }
        }
    }

    private func ambiguousTargetsAdvisory(
        _ ambiguousTargets: [DashboardMermaidAmbiguousTarget]
    ) -> some View {
        let selectors = ambiguousTargets.map(\.id).joined(separator: ", ")
        return HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Image(systemName: "info.circle.fill")
                .foregroundStyle(ObserveColors.severityWarning)
            Text(
                "Duplicate selectors are unavailable for binding: \(selectors). "
                    + "Give each parallel transition a distinct label to bind it."
            )
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(ObserveSpacing.xs)
        .background(ObserveColors.severityWarningSurface, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
    }

    internal func addDiagramBinding(
        to widget: DashboardWidgetDraft,
        availableTargets: [DashboardMermaidTarget]
    ) {
        var updated = widget.bindings
        let defaultTarget = availableTargets.first?.id ?? ""
        let defaultQuery = session.draft.queries.sorted(by: { $0.name < $1.name }).first?.name
        updated.append(
            DashboardDiagramBindingDraft(
                target: defaultTarget,
                query: defaultQuery
            )
        )
        mutateWidget { try $0.setBindings(updated) }
    }

    internal func updateDiagramBinding(
        in widget: DashboardWidgetDraft,
        at index: Int,
        mutate: (inout DashboardDiagramBindingDraft) -> Void
    ) {
        var updated = widget.bindings
        guard updated.indices.contains(index) else { return }
        mutate(&updated[index])
        mutateWidget { try $0.setBindings(updated) }
    }

    internal func moveDiagramBinding(
        in widget: DashboardWidgetDraft,
        from sourceIndex: Int,
        to destinationIndex: Int
    ) {
        var updated = widget.bindings
        guard updated.indices.contains(sourceIndex), updated.indices.contains(destinationIndex) else {
            return
        }
        let item = updated.remove(at: sourceIndex)
        updated.insert(item, at: destinationIndex)
        mutateWidget { try $0.setBindings(updated) }
    }

    internal func removeDiagramBinding(in widget: DashboardWidgetDraft, at index: Int) {
        var updated = widget.bindings
        guard updated.indices.contains(index) else { return }
        updated.remove(at: index)
        mutateWidget { try $0.setBindings(updated) }
    }
}
