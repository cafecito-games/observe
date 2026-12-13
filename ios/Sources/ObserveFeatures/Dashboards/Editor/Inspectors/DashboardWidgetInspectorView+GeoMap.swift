// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    @ViewBuilder
    internal func geoMapDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.mapScope) {
            mapScopeControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.regionDimension) {
            regionDimensionControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func mapScopeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Map Scope",
            hint: "Bundled offline geographic boundaries: World (ISO-3166-1), US States (ISO-3166-2:US), or Europe.",
            isHighlighted: isFocused(.mapScope),
            diagnostics: diagnostics(for: .mapScope, in: allDiagnostics)
        ) {
            Picker(
                "Map Scope",
                selection: Binding(
                    get: { widget.effectiveMapScope },
                    set: { newScope in mutateWidget { $0.setMapScope(newScope) } }
                )
            ) {
                Text("World").tag(DashboardGeoMapScope.world)
                Text("US States").tag(DashboardGeoMapScope.usStates)
                Text("Europe").tag(DashboardGeoMapScope.europe)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Map scope")
        }
    }

    private func regionDimensionControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Region Dimension",
            hint: "Optional explicit group_by dimension carrying ISO region codes (must match group_by when set).",
            isHighlighted: isFocused(.regionDimension),
            diagnostics: diagnostics(for: .regionDimension, in: allDiagnostics)
        ) {
            TextField(
                "Match group_by dimension (e.g. country)",
                text: Binding(
                    get: { widget.regionDimension ?? "" },
                    set: { newValue in
                        let trimmed = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
                        mutateWidget { $0.setRegionDimension(trimmed.isEmpty ? nil : trimmed) }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Region dimension")
        }
    }
}
