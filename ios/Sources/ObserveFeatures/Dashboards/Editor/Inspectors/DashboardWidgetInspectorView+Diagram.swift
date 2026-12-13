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
        let resolvedTargets = DashboardDiagramInspectorTargets.resolve(for: widget.mermaid)
        DashboardInspectorSectionCard(title: "Mermaid Diagram") {
            mermaidSourceEditor(widget: widget, allDiagnostics: allDiagnostics)
            if !resolvedTargets.ambiguousSelectors.isEmpty {
                ambiguousSelectorsAdvisory(selectors: resolvedTargets.ambiguousSelectors)
            }
            diagramBindingsEditor(
                widget: widget,
                resolvedTargets: resolvedTargets,
                allDiagnostics: allDiagnostics
            )
        }
    }
    @ViewBuilder
    private func mermaidSourceEditor(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Mermaid Source",
            hint: "Use flowchart LR/TD, architecture-beta, or stateDiagram-v2 syntax. "
                + "Bind nodes, services, groups, states, or unique edges and transitions.",
            isHighlighted: isFocused(.mermaid),
            diagnostics: diagnostics(for: .mermaid, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                HStack {
                    Spacer()
                    Menu {
                        ForEach(DashboardDiagramStarterTemplate.allCases) { template in
                            Button(template.title) {
                                mutateWidget { $0.setMermaid(template.mermaidSource) }
                            }
                        }
                    } label: {
                        Label("Insert Template", systemImage: "doc.text")
                            .font(ObserveTypography.captionSemibold)
                    }
                    .accessibilityLabel("Insert Mermaid diagram template")
                }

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
    }

    private func ambiguousSelectorsAdvisory(selectors: [String]) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Image(systemName: "info.circle.fill")
                .foregroundStyle(ObserveColors.severityWarning)
                .font(ObserveTypography.caption)
            VStack(alignment: .leading, spacing: 2) {
                Text("Duplicate selectors cannot be bound")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(
                    "Ambiguous selectors (\(selectors.joined(separator: ", "))) still render statically "
                        + "but are excluded from target bindings."
                )
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
            }
        }
        .padding(ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityWarningSurface, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
    }

    @ViewBuilder
    private func diagramBindingsEditor(
        widget: DashboardWidgetDraft,
        resolvedTargets: DashboardDiagramInspectorTargets,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Live Bindings",
            hint: "Attach declared queries or formulas to diagram nodes, states, services, groups, "
                + "or unique edges and transitions.",
            isHighlighted: isFocused(.bindings),
            diagnostics: diagnostics(for: .bindings, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ForEach(Array(widget.bindings.enumerated()), id: \.element.id) { index, binding in
                    diagramBindingRow(
                        widget: widget,
                        binding: binding,
                        index: index,
                        resolvedTargets: resolvedTargets
                    )
                }

                Button {
                    addDiagramBinding(to: widget, availableTargets: resolvedTargets.bindable)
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

    internal func addDiagramBinding(
        to widget: DashboardWidgetDraft,
        availableTargets: [DashboardDiagramInspectorTargetOption]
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
