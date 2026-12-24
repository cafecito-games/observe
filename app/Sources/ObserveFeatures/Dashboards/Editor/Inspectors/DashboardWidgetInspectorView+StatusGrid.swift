// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func topHint(for widget: DashboardWidgetDraft) -> String? {
        switch widget.kind.knownType {
        case .pie:
            return "Keep the top N slices; remaining positive slices roll into Other so shares total 100%."
        case .treemap:
            return "Keep the top N children per parent; remaining positive siblings roll into a per-parent "
                + "Other tile without altering parent totals."
        case .statusGrid:
            return "Optional client-side cap on displayed tiles; displays a partial-coverage banner when capped."
        case .geoMap:
            return "Caps visible rows in the ranked region list without truncating map shading."
        default:
            return nil
        }
    }

    @ViewBuilder
    internal func statusGridDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.freshness) {
            freshnessField(allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.statusSort) {
            statusSortControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.tileValues) {
            tileValuesControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func freshnessField(
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Freshness Window",
            hint: "Maximum sample age before a host classifies as Unknown (positive duration >= 10s; default 5m).",
            isHighlighted: isFocused(.freshness),
            diagnostics: diagnostics(for: .freshness, in: allDiagnostics)
                + (freshnessError.map { [DashboardInspectorDiagnostic(field: "freshness", message: $0)] } ?? [])
        ) {
            TextField("5m", text: $freshnessDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Freshness window")
                .onChange(of: freshnessDraft) { _, newValue in
                    commitFreshness(newValue)
                }
        }
    }

    private func statusSortControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Tile Sort Order",
            hint: "Name keeps unchanged hosts in fixed slots across refreshes; Severity prioritizes failed hosts.",
            isHighlighted: isFocused(.statusSort),
            diagnostics: diagnostics(for: .statusSort, in: allDiagnostics)
        ) {
            Picker(
                "Tile Sort Order",
                selection: Binding(
                    get: { widget.effectiveStatusSort },
                    set: { newSort in mutateWidget { $0.setStatusSort(newSort) } }
                )
            ) {
                Text("Name").tag(DashboardStatusGridSort.name)
                Text("Severity").tag(DashboardStatusGridSort.severity)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Tile sort order")
        }
    }

    private func tileValuesControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Tile Values",
            isHighlighted: isFocused(.tileValues),
            diagnostics: diagnostics(for: .tileValues, in: allDiagnostics)
        ) {
            Toggle(
                "Show latest value on tiles",
                isOn: Binding(
                    get: { widget.tileValues },
                    set: { enabled in mutateWidget { $0.setTileValues(enabled) } }
                )
            )
            .font(ObserveTypography.body)
        }
    }

    private func commitFreshness(_ rawValue: String) {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            freshnessError = nil
            setUncommittedError(nil, for: "freshness")
            mutateWidget { $0.setFreshness(nil) }
            return
        }
        guard let seconds = DashboardDurationParser.parsePositiveDuration(trimmed), seconds.isFinite else {
            let message = "Freshness must be a positive duration (e.g. 5m)."
            freshnessError = message
            setUncommittedError(message, for: "freshness")
            return
        }
        guard seconds >= TimeRange.minimumStep else {
            let message = "Freshness must be at least 10s."
            freshnessError = message
            setUncommittedError(message, for: "freshness")
            return
        }
        freshnessError = nil
        setUncommittedError(nil, for: "freshness")
        mutateWidget { $0.setFreshness(trimmed) }
    }
}
