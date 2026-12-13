// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func groupByControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let isTreemap = widget.kind.knownType == .treemap
        return DashboardInspectorFieldRow(
            label: isTreemap ? "Hierarchy Dimensions (Group By)" : "Group By",
            hint: isTreemap
                ? "Ordered hierarchy levels: outermost parent first, leaf dimension last."
                : nil,
            isHighlighted: isFocused(.groupBy),
            diagnostics: diagnostics(for: .groupBy, in: allDiagnostics)
        ) {
            DashboardInspectorTokenListControl(
                label: "Group By",
                addPlaceholder: "Add dimension",
                items: widget.groupBy,
                allowReorder: isTreemap
            ) { updated in
                mutateWidget { $0.setGroupBy(updated) }
            }
        }
    }

    @ViewBuilder
    internal func treemapDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.treemapLabels) {
            treemapLabelsControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.treemapColour) {
            treemapColourControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func treemapLabelsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Treemap Labels",
            isHighlighted: isFocused(.treemapLabels),
            diagnostics: diagnostics(for: .treemapLabels, in: allDiagnostics)
        ) {
            Picker(
                "Treemap Labels",
                selection: Binding(
                    get: { widget.effectiveTreemapLabels },
                    set: { newLabels in mutateWidget { $0.setTreemapLabels(newLabels) } }
                )
            ) {
                Text("Both (Name, Value & %)").tag(DashboardTreemapLabels.both)
                Text("Value").tag(DashboardTreemapLabels.value)
                Text("Percent").tag(DashboardTreemapLabels.percent)
                Text("Name only").tag(DashboardTreemapLabels.name)
                Text("None").tag(DashboardTreemapLabels.none)
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Treemap labels")
        }
    }

    private func treemapColourControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Treemap Colour",
            isHighlighted: isFocused(.treemapColour),
            diagnostics: diagnostics(for: .treemapColour, in: allDiagnostics)
        ) {
            Picker(
                "Treemap Colour",
                selection: Binding(
                    get: { widget.effectiveTreemapColour },
                    set: { newColour in mutateWidget { $0.setTreemapColour(newColour) } }
                )
            ) {
                Text("Parent hue family").tag(DashboardTreemapColourMode.parent)
                Text("Per leaf").tag(DashboardTreemapColourMode.leaf)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Treemap colour")
        }
    }
}
