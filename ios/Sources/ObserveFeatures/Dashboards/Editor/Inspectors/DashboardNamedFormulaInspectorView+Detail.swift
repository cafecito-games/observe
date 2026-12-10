// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardNamedFormulaInspectorView {
    internal var collectionCard: some View {
        DashboardInspectorSectionCard(
            title: "Named Formulas",
            subtitle: "Reusable arithmetic expressions over declared queries and formulas."
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("New formula name", text: $newFormulaName)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("New named formula name")
                    .onSubmit { addFormula() }

                Button("Add") { addFormula() }
                    .buttonStyle(.borderedProminent)
                    .disabled(newFormulaName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Add named formula")
            }

            if let addError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: "name", message: addError)]
                )
            }

            if sortedFormulas.isEmpty {
                Text("No named formulas declared.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(sortedFormulas) { formula in
                        formulaListRow(formula)
                    }
                }
            }
        }
    }

    private func formulaListRow(_ formula: DashboardNamedFormulaDraft) -> some View {
        let isSelected = activeFormula?.id == formula.id
        return HStack(spacing: ObserveSpacing.xs) {
            Button {
                try? session.select(.namedFormula(formula.id))
            } label: {
                HStack {
                    Text(formula.name)
                        .font(ObserveTypography.code)
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textPrimary)
                    Spacer(minLength: 0)
                    Text(formula.expression.isEmpty ? "empty" : formula.expression)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Select named formula \(formula.name)")

            Button(role: .destructive) {
                requestDelete(formulaID: formula.id)
            } label: {
                Image(systemName: "trash").font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Delete named formula \(formula.name)")
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(
            isSelected ? ObserveColors.surfaceSelected : ObserveColors.surfaceControl,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
    }

    internal func detailCard(
        for formula: DashboardNamedFormulaDraft,
        referenceIndex: DashboardInspectorReferenceIndex
    ) -> some View {
        let impact = session.namedFormulaRefactorImpact(id: formula.id)
        let isExpressionHighlighted =
            focusedTarget == .namedFormulaField(id: formula.id, field: "expression")

        return DashboardInspectorSectionCard(
            title: "Formula: \(formula.name)",
            subtitle: "Evaluated on the server; client checks syntax, names, and cycles."
        ) {
            renameField(for: formula)
            if let impact, impact.hasReferences || impact.isBlockedByUnparsableFormulas {
                impactBanner(impact)
            }
            DashboardFormulaEditorView(
                label: "Expression",
                expression: formula.expression,
                symbols: referenceIndex.formulaSymbols,
                editingFormulaName: formula.name,
                serverDiagnostics: serverDiagnostics,
                isHighlighted: isExpressionHighlighted
            ) { newExpression in
                try? session.updateNamedFormula(id: formula.id, expression: newExpression)
                onSessionMutated?()
            }
        }
    }

    private func renameField(for formula: DashboardNamedFormulaDraft) -> some View {
        DashboardInspectorFieldRow(
            label: "Formula Name",
            isHighlighted: focusedTarget == .namedFormulaField(id: formula.id, field: "name"),
            diagnostics: renameError.map {
                [DashboardInspectorDiagnostic(field: "name", message: $0)]
            } ?? []
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("Formula name", text: $renameDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Named formula name")
                    .onSubmit { applyRename(for: formula) }

                Button("Rename") { applyRename(for: formula) }
                    .buttonStyle(.bordered)
                    .disabled(renameDraft == formula.name || renameDraft.isEmpty)
                    .accessibilityLabel("Apply formula rename")
            }
        }
    }

    private func impactBanner(_ impact: DashboardRefactorImpact) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            if !impact.references.isEmpty {
                Text("Referenced by \(impact.references.count) consumer(s)")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            if impact.isBlockedByUnparsableFormulas {
                Text("Rename blocked: fix unparsable formulas first.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.severityCritical)
            }
        }
        .padding(ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            ObserveColors.surfaceRecessed,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
    }
}
