// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func unitField(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let hint =
            widget.effectiveStackMode == .percent
            ? "Formats raw values shown alongside 100% shares (e.g. req/s, ms)."
            : "Optional display unit (e.g. ms, %, req/s)."
        return DashboardInspectorFieldRow(
            label: "Unit",
            hint: hint,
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

    internal func stackModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Stack Mode",
            hint: "Stack raw values or normalize each bucket to 100% shares.",
            isHighlighted: isFocused(.stackMode),
            diagnostics: diagnostics(for: .stackMode, in: allDiagnostics)
        ) {
            Picker(
                "Stack Mode",
                selection: Binding(
                    get: { widget.effectiveStackMode },
                    set: { newMode in
                        mutateWidget { $0.setStackMode(newMode == .percent ? .percent : nil) }
                    }
                )
            ) {
                Text("Absolute").tag(DashboardStackMode.absolute)
                Text("100% Normalized").tag(DashboardStackMode.percent)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Stack mode")
        }
    }

    internal func histogramModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Display Mode",
            hint: "Render frequency bars (default) or a 0%–100% cumulative distribution curve.",
            isHighlighted: isFocused(.histogramMode),
            diagnostics: diagnostics(for: .histogramMode, in: allDiagnostics)
        ) {
            Picker(
                "Display Mode",
                selection: Binding(
                    get: { widget.effectiveHistogramMode },
                    set: { newMode in mutateWidget { $0.setHistogramMode(newMode) } }
                )
            ) {
                Text("Bars").tag(DashboardHistogramMode.bars)
                Text("Cumulative (CDF)").tag(DashboardHistogramMode.cdf)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Histogram display mode")
        }
    }
}
