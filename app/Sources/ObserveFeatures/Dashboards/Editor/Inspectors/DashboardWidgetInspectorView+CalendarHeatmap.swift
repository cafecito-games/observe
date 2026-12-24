// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private static let commonTimeZones: [String] = [
        "UTC",
        "America/New_York",
        "America/Chicago",
        "America/Los_Angeles",
        "Europe/London",
        "Europe/Berlin",
        "Asia/Kolkata",
        "Asia/Tokyo",
        "Australia/Sydney",
    ]

    @ViewBuilder
    internal func calendarHeatmapDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.timeZone) {
            timeZoneField(allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.weekStart) {
            weekStartControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.colourScale) {
            colourScaleControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func timeZoneField(
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Time Zone",
            hint: "IANA identifier (UTC or Area/Location, e.g. America/New_York). Bucket step derives automatically.",
            isHighlighted: isFocused(.timeZone),
            diagnostics: diagnostics(for: .timeZone, in: allDiagnostics)
                + (timeZoneError.map { [DashboardInspectorDiagnostic(field: "time_zone", message: $0)] } ?? [])
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("UTC", text: $timeZoneDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Calendar time zone")
                    .onChange(of: timeZoneDraft) { _, newValue in
                        commitTimeZone(newValue)
                    }

                Menu {
                    ForEach(Self.commonTimeZones, id: \.self) { zone in
                        Button(zone) {
                            timeZoneDraft = zone
                        }
                    }
                } label: {
                    Image(systemName: "globe")
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .padding(ObserveSpacing.xs)
                        .background(ObserveColors.surfaceControl)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                }
                .accessibilityLabel("Common time zones")
            }
        }
    }

    private func weekStartControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Week Start",
            hint: "First weekday row in each week column.",
            isHighlighted: isFocused(.weekStart),
            diagnostics: diagnostics(for: .weekStart, in: allDiagnostics)
        ) {
            Picker(
                "Week Start",
                selection: Binding(
                    get: { widget.effectiveWeekStart },
                    set: { newStart in mutateWidget { $0.setWeekStart(newStart) } }
                )
            ) {
                Text("Monday").tag(DashboardWeekStart.monday)
                Text("Sunday").tag(DashboardWeekStart.sunday)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Week start")
        }
    }

    private func colourScaleControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Colour Scale",
            hint: "Sequential blue ramp for volume; Severity amber-to-crimson ramp for incidents.",
            isHighlighted: isFocused(.colourScale),
            diagnostics: diagnostics(for: .colourScale, in: allDiagnostics)
        ) {
            Picker(
                "Colour Scale",
                selection: Binding(
                    get: { widget.effectiveColourScale },
                    set: { newScale in mutateWidget { $0.setColourScale(newScale) } }
                )
            ) {
                Text("Sequential").tag(DashboardColourScale.sequential)
                Text("Severity").tag(DashboardColourScale.severity)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Colour scale")
        }
    }

    private func commitTimeZone(_ rawValue: String) {
        if rawValue.isEmpty {
            timeZoneError = nil
            setUncommittedError(nil, for: "time_zone")
            mutateWidget { $0.setTimeZone(nil) }
            return
        }
        guard DashboardTimeZoneResolver.isValid(rawValue) else {
            let message = "Time zone must be \"UTC\" or a valid IANA Area/Location (e.g. America/New_York)."
            timeZoneError = message
            setUncommittedError(message, for: "time_zone")
            return
        }
        timeZoneError = nil
        setUncommittedError(nil, for: "time_zone")
        mutateWidget { $0.setTimeZone(rawValue) }
    }
}
