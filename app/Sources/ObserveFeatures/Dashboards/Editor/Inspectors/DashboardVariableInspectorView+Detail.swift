// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardVariableInspectorView {
    internal func variableListRow(_ variable: DashboardVariableDraft, at index: Int) -> some View {
        let isSelected = activeVariable?.id == variable.id
        return HStack(spacing: ObserveSpacing.xs) {
            Button {
                try? session.select(.variable(variable.id))
            } label: {
                HStack(spacing: ObserveSpacing.xs) {
                    Text("$\(variable.name)")
                        .font(ObserveTypography.code)
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textPrimary)
                    Spacer(minLength: 0)
                    Text(variable.from == .dimension ? "dimension" : "explicit (\(variable.values.count))")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Select variable \(variable.name)")

            variableRowActionButtons(variable, at: index)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(
            isSelected ? ObserveColors.surfaceSelected : ObserveColors.surfaceControl,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
    }

    private func variableRowActionButtons(_ variable: DashboardVariableDraft, at index: Int) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Button {
                try? session.moveVariable(id: variable.id, toIndex: max(0, index - 1))
                onSessionMutated?()
            } label: {
                Image(systemName: "arrow.up").font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .disabled(index == 0)
            .accessibilityLabel("Move variable \(variable.name) up")

            Button {
                let lastIndex = max(0, session.draft.variables.count - 1)
                try? session.moveVariable(id: variable.id, toIndex: min(lastIndex, index + 1))
                onSessionMutated?()
            } label: {
                Image(systemName: "arrow.down").font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .disabled(index >= session.draft.variables.count - 1)
            .accessibilityLabel("Move variable \(variable.name) down")

            Button(role: .destructive) {
                requestDelete(variableID: variable.id)
            } label: {
                Image(systemName: "trash").font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Delete variable \(variable.name)")
        }
    }

    internal func detailCard(for variable: DashboardVariableDraft) -> some View {
        let localDiagnostics = DashboardInspectorValidation.validateVariable(variable, in: session.draft)
        let allDiagnostics = serverDiagnostics + localDiagnostics
        let impact = session.variableRefactorImpact(id: variable.id)
        let mode: DashboardVariableMode = variable.from == .dimension ? .dimension : .explicitValues

        return DashboardInspectorSectionCard(
            title: "Variable: $\(variable.name)",
            subtitle: "Renaming rewrites exact $\(variable.name) references atomically."
        ) {
            renameField(for: variable, allDiagnostics: allDiagnostics)
            if let impact, impact.hasReferences || impact.hasWarnings {
                referenceImpactSummary(impact)
            }
            modePicker(for: variable, mode: mode, allDiagnostics: allDiagnostics)
            if mode == .explicitValues {
                explicitValuesControls(for: variable, allDiagnostics: allDiagnostics)
            } else {
                dimensionDefaultControl(for: variable, allDiagnostics: allDiagnostics)
            }
            DashboardInspectorUnknownFieldsBanner(keys: variable.unknownFields.keys.sorted())
        }
    }

    private func renameField(
        for variable: DashboardVariableDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Name",
            isHighlighted: focusedTarget == .variableField(id: variable.id, field: "name"),
            diagnostics: diagnostics(for: "name", in: allDiagnostics)
                + (renameError.map { [DashboardInspectorDiagnostic(field: "name", message: $0)] } ?? [])
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("Variable name", text: $renameDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Variable name")
                    .onSubmit { applyRename(for: variable) }

                Button("Rename") { applyRename(for: variable) }
                    .buttonStyle(.bordered)
                    .disabled(renameDraft == variable.name || renameDraft.isEmpty)
                    .accessibilityLabel("Apply variable rename")
            }
        }
    }

    private func modePicker(
        for variable: DashboardVariableDraft,
        mode: DashboardVariableMode,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Value Source",
            isHighlighted: focusedTarget == .variableField(id: variable.id, field: "from"),
            diagnostics: diagnostics(for: "from", in: allDiagnostics)
        ) {
            Picker(
                "Value Source",
                selection: Binding(
                    get: { mode },
                    set: { requestModeSwitch(for: variable.id, to: $0) }
                )
            ) {
                Text("Dimension (Dynamic)").tag(DashboardVariableMode.dimension)
                Text("Explicit Values").tag(DashboardVariableMode.explicitValues)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Variable value source")
        }
    }

    @ViewBuilder
    private func explicitValuesControls(
        for variable: DashboardVariableDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Allowed Values",
            hint: "Add each allowed option individually.",
            isHighlighted: focusedTarget == .variableField(id: variable.id, field: "values"),
            diagnostics: diagnostics(matchingPrefix: "values", in: allDiagnostics)
        ) {
            DashboardInspectorTokenListControl(
                label: "Allowed Values",
                addPlaceholder: "Add value",
                items: variable.values
            ) { updatedValues in
                try? session.updateVariable(id: variable.id) { mutation in
                    mutation.setValues(updatedValues)
                    if let currentDefault = mutation.defaultValue, !updatedValues.contains(currentDefault) {
                        mutation.setDefaultValue(nil)
                    }
                }
                onSessionMutated?()
            }
        }

        DashboardInspectorFieldRow(
            label: "Default Value",
            isHighlighted: focusedTarget == .variableField(id: variable.id, field: "default"),
            diagnostics: diagnostics(for: "default", in: allDiagnostics)
        ) {
            Picker(
                "Default Value",
                selection: Binding(
                    get: { variable.defaultValue },
                    set: { newDefault in
                        try? session.updateVariable(id: variable.id) { $0.setDefaultValue(newDefault) }
                        onSessionMutated?()
                    }
                )
            ) {
                Text("None").tag(String?.none)
                ForEach(variable.values, id: \.self) { value in
                    Text(value).tag(Optional(value))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Default variable value")
        }
    }

    private func dimensionDefaultControl(
        for variable: DashboardVariableDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Default Value (Optional)",
            hint: "Discovered values are populated when viewing the board, not in edit mode.",
            isHighlighted: focusedTarget == .variableField(id: variable.id, field: "default"),
            diagnostics: diagnostics(for: "default", in: allDiagnostics)
        ) {
            TextField("Optional default", text: $dimensionDefaultDraft)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Optional default value")
                .onChange(of: dimensionDefaultDraft) { _, newValue in
                    try? session.updateVariable(id: variable.id) { $0.setDefaultValue(newValue) }
                    onSessionMutated?()
                }
        }
    }

    private func referenceImpactSummary(_ impact: DashboardRefactorImpact) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            if !impact.references.isEmpty {
                Text("Referenced by \(impact.references.count) field(s):")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
                ForEach(impact.references.prefix(5)) { ref in
                    Text("• \(ref.displayTitle) (\(ref.field))")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            ForEach(Array(impact.unknownObjectWarnings.prefix(3))) { warning in
                Text(warning.description)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.severityWarning)
            }
        }
        .padding(ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceRecessed, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func diagnostics(
        for field: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field == field }
    }

    private func diagnostics(
        matchingPrefix prefix: String,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { $0.field?.hasPrefix(prefix) == true }
    }
}
