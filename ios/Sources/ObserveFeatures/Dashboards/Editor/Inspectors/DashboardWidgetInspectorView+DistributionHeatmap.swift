// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func heatmapModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Heatmap Mode",
            hint: "Group plots series intensity over time; Distribution plots time-sliced value intervals.",
            isHighlighted: isFocused(.heatmapMode),
            diagnostics: diagnostics(for: .heatmapMode, in: allDiagnostics)
        ) {
            Picker(
                "Heatmap Mode",
                selection: Binding(
                    get: { widget.effectiveHeatmapMode },
                    set: { requestHeatmapModeSwitch(to: $0) }
                )
            ) {
                Text("Group").tag(DashboardHeatmapMode.group)
                Text("Distribution").tag(DashboardHeatmapMode.distribution)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Heatmap mode")
        }
    }

    internal func stepField(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let isDistributionHeatmap =
            widget.kind.knownType == .heatmap && widget.effectiveHeatmapMode == .distribution
        let hint =
            isDistributionHeatmap
            ? "Required positive duration divisible by 10s (for example, 10s, 1m, 5m)."
            : "Positive duration (for example, 1m)."
        let placeholder = isDistributionHeatmap ? "e.g. 1m" : "Auto step"

        return DashboardInspectorFieldRow(
            label: "Bucket Step",
            hint: hint,
            isHighlighted: isFocused(.step),
            diagnostics: diagnostics(for: .step, in: allDiagnostics)
                + (stepError.map { [DashboardInspectorDiagnostic(field: "step", message: $0)] } ?? [])
        ) {
            TextField(placeholder, text: $stepDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Bucket step")
                .onChange(of: stepDraft) { _, newValue in
                    commitStep(newValue, requiresDivisibleByTenSeconds: isDistributionHeatmap)
                }
        }
    }
}
