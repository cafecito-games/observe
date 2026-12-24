// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    @ViewBuilder
    internal func pieDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.pieStyle) {
            pieStyleControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.showTotal) && (widget.effectivePieStyle == .donut || widget.showTotal) {
            pieShowTotalControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.pieLabels) {
            pieLabelsControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func pieStyleControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Pie Style",
            isHighlighted: isFocused(.pieStyle),
            diagnostics: diagnostics(for: .pieStyle, in: allDiagnostics)
        ) {
            Picker(
                "Pie Style",
                selection: Binding(
                    get: { widget.effectivePieStyle },
                    set: { newStyle in
                        mutateWidget { mutation in
                            mutation.setPieStyle(newStyle)
                            if newStyle != .donut && mutation.widget.showTotal {
                                mutation.setShowTotal(false)
                            }
                        }
                    }
                )
            ) {
                Text("Pie").tag(DashboardPieStyle.pie)
                Text("Donut").tag(DashboardPieStyle.donut)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Pie style")
        }
    }

    private func pieShowTotalControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Center Total",
            hint: "Displays the complete window total in the donut center cutout.",
            isHighlighted: isFocused(.showTotal),
            diagnostics: diagnostics(for: .showTotal, in: allDiagnostics)
        ) {
            Toggle(
                "Show center total",
                isOn: Binding(
                    get: { widget.showTotal },
                    set: { enabled in mutateWidget { $0.setShowTotal(enabled) } }
                )
            )
            .font(ObserveTypography.body)
            .disabled(widget.effectivePieStyle != .donut && !widget.showTotal)
        }
    }

    private func pieLabelsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Slice Labels",
            isHighlighted: isFocused(.pieLabels),
            diagnostics: diagnostics(for: .pieLabels, in: allDiagnostics)
        ) {
            Picker(
                "Slice Labels",
                selection: Binding(
                    get: { widget.effectivePieLabels },
                    set: { newLabels in mutateWidget { $0.setPieLabels(newLabels) } }
                )
            ) {
                Text("Percent").tag(DashboardPieLabels.percent)
                Text("Value").tag(DashboardPieLabels.value)
                Text("Both").tag(DashboardPieLabels.both)
                Text("None").tag(DashboardPieLabels.none)
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Slice labels")
        }
    }
}
