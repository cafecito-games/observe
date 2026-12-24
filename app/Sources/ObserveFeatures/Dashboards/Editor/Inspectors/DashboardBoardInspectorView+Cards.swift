// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardBoardInspectorView {
    internal func identityCard(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorSectionCard(
            title: "Dashboard",
            subtitle: "Board identity and schema version."
        ) {
            DashboardInspectorFieldRow(
                label: "Storage Name (Immutable)",
                hint: "Used as the storage key and URL path segment.",
                isHighlighted: focusedTarget == .boardField("dashboard"),
                diagnostics: diagnostics(for: "dashboard", in: allDiagnostics)
            ) {
                HStack {
                    Text(session.dashboardName)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .textSelection(.enabled)
                    Spacer(minLength: 0)
                    Text("v\(session.draft.version)")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .padding(.horizontal, ObserveSpacing.xs)
                        .padding(.vertical, ObserveSpacing.xxs)
                        .background(ObserveColors.surfaceRecessed, in: Capsule())
                        .accessibilityLabel("Schema version \(session.draft.version)")
                }
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs)
                .background(
                    ObserveColors.surfaceRecessed,
                    in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
                )
            }

            DashboardInspectorFieldRow(
                label: "Title",
                isHighlighted: focusedTarget == .boardField("title"),
                diagnostics: diagnostics(for: "title", in: allDiagnostics)
                    + (titleError.map { [DashboardInspectorDiagnostic(field: "title", message: $0)] } ?? [])
            ) {
                TextField("Dashboard title", text: $titleDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.body)
                    .accessibilityLabel("Dashboard title")
                    .onChange(of: titleDraft) { _, newValue in commitTitle(newValue) }
            }
        }
    }

    internal func defaultsCard(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorSectionCard(
            title: "Defaults",
            subtitle: "Inherited by queries and widgets unless overridden."
        ) {
            projectField(allDiagnostics: allDiagnostics)
            rangeField(allDiagnostics: allDiagnostics)
            refreshField(allDiagnostics: allDiagnostics)
        }
    }

    private func projectField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Default Project",
            hint: "Optional project ID, slug, or $variable.",
            isHighlighted: focusedTarget == .boardField("project"),
            diagnostics: diagnostics(for: "project", in: allDiagnostics)
        ) {
            TextField("All projects", text: $projectDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Default project")
                .onChange(of: projectDraft) { _, newValue in
                    try? session.setProject(newValue)
                    onSessionMutated?()
                }
        }
    }

    private func rangeField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Default Range",
            hint: "Positive duration (default \(DashboardDocument.defaultRange)).",
            isHighlighted: focusedTarget == .boardField("range"),
            diagnostics: diagnostics(for: "range", in: allDiagnostics)
                + (rangeError.map { [DashboardInspectorDiagnostic(field: "range", message: $0)] } ?? [])
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                TextField(DashboardDocument.defaultRange, text: $rangeDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Default range")
                    .onChange(of: rangeDraft) { _, newValue in commitRange(newValue) }

                durationPresetRow(presets: Self.rangePresets, current: rangeDraft) { rangeDraft = $0 }
            }
        }
    }

    private func refreshField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Auto-Refresh",
            hint: "Positive duration (default \(DashboardDocument.defaultRefresh)).",
            isHighlighted: focusedTarget == .boardField("refresh"),
            diagnostics: diagnostics(for: "refresh", in: allDiagnostics)
                + (refreshError.map { [DashboardInspectorDiagnostic(field: "refresh", message: $0)] } ?? [])
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                TextField(DashboardDocument.defaultRefresh, text: $refreshDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Auto-refresh interval")
                    .onChange(of: refreshDraft) { _, newValue in commitRefresh(newValue) }

                durationPresetRow(presets: Self.refreshPresets, current: refreshDraft) { refreshDraft = $0 }
            }
        }
    }

    internal func glanceCard(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorSectionCard(
            title: "Glance Mode",
            subtitle: "Chromeless wall-mounted iPad presentation."
        ) {
            glanceSectionsField(allDiagnostics: allDiagnostics)
            glanceDimAfterField(allDiagnostics: allDiagnostics)
            glanceAlertTakeoverField(allDiagnostics: allDiagnostics)
        }
    }

    private func glanceSectionsField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        let selectedSections = Set(session.draft.glance?.sections ?? [])
        return DashboardInspectorFieldRow(
            label: "Visible Sections",
            hint: "Leave all unchecked to display all sections in glance mode.",
            isHighlighted: focusedTarget == .glanceField("sections"),
            diagnostics: diagnostics(matchingPrefix: "glance.sections", in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(session.draft.sections) { section in
                    Toggle(
                        isOn: Binding(
                            get: { selectedSections.contains(section.sectionID) },
                            set: { toggleGlanceSection(section.sectionID, selected: $0) }
                        )
                    ) {
                        HStack(spacing: ObserveSpacing.xs) {
                            Text(section.title).font(ObserveTypography.body)
                            Text(section.sectionID)
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textTertiary)
                        }
                    }
                    .accessibilityLabel("Include section \(section.title) in glance mode")
                }
            }
        }
    }

    private func glanceDimAfterField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Dim After (24-hour HH:MM)",
            hint: "Local clock time after which brightness and refresh cadence dim.",
            isHighlighted: focusedTarget == .glanceField("dim_after"),
            diagnostics: diagnostics(for: "glance.dim_after", in: allDiagnostics)
                + (dimAfterError.map {
                    [DashboardInspectorDiagnostic(field: "glance.dim_after", message: $0)]
                } ?? [])
        ) {
            TextField("e.g. 22:00", text: $dimAfterDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Glance dim after time")
                .onChange(of: dimAfterDraft) { _, newValue in commitDimAfter(newValue) }
        }
    }

    private func glanceAlertTakeoverField(allDiagnostics: [DashboardInspectorDiagnostic]) -> some View {
        DashboardInspectorFieldRow(
            label: "Alert Takeover Level",
            isHighlighted: focusedTarget == .glanceField("alert_takeover"),
            diagnostics: diagnostics(for: "glance.alert_takeover", in: allDiagnostics)
        ) {
            Picker(
                "Alert Takeover",
                selection: Binding(
                    get: { session.draft.glance?.alertTakeover },
                    set: { newLevel in
                        try? session.updateGlance { $0.setAlertTakeover(newLevel) }
                        onSessionMutated?()
                    }
                )
            ) {
                Text("Default (Off)").tag(DashboardAlertTakeoverLevel?.none)
                ForEach(DashboardAlertTakeoverLevel.allCases, id: \.self) { level in
                    Text(level.rawValue.capitalized).tag(Optional(level))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Alert takeover level")
        }
    }

    private func durationPresetRow(
        presets: [String],
        current: String,
        onSelect: @escaping (String) -> Void
    ) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(presets, id: \.self) { preset in
                    let isSelected = current == preset
                    Button(preset) { onSelect(preset) }
                        .font(ObserveTypography.codeCompact)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .padding(.vertical, ObserveSpacing.xxs)
                        .background(
                            isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                            in: Capsule()
                        )
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                        .buttonStyle(.plain)
                }
            }
        }
    }
}
