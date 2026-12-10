// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Persistent right-inspector view for ordered board template variables (`from: dimension` or
/// explicit `values`, constrained default picker, reorder, safe `$name` rename, and delete impact).
@MainActor
public struct DashboardVariableInspectorView: View {
    public let session: DashboardEditSession
    public let selectedVariableID: UUID?
    public let focusedTarget: DashboardInspectorFieldTarget?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let onSessionMutated: (() -> Void)?

    @State internal var newVariableName: String = ""
    @State internal var addError: String?
    @State internal var renameDraft: String = ""
    @State internal var renameError: String?
    @State internal var dimensionDefaultDraft: String = ""
    @State internal var pendingModeSwitch: DashboardVariableModeSwitchPlan?
    @State internal var pendingDeleteVariableID: UUID?
    @State internal var pendingDeleteImpact: DashboardRefactorImpact?

    public init(
        session: DashboardEditSession,
        selectedVariableID: UUID? = nil,
        focusedTarget: DashboardInspectorFieldTarget? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        onSessionMutated: (() -> Void)? = nil
    ) {
        self.session = session
        self.selectedVariableID = selectedVariableID
        self.focusedTarget = focusedTarget
        self.serverDiagnostics = serverDiagnostics
        self.onSessionMutated = onSessionMutated
    }

    internal var activeVariable: DashboardVariableDraft? {
        if let selectedVariableID, let found = session.variable(id: selectedVariableID) {
            return found
        }
        if case .variable(let id) = session.selection {
            return session.variable(id: id)
        }
        return session.draft.variables.first
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            collectionCard
            if let variable = activeVariable {
                detailCard(for: variable)
            }
        }
        .onAppear { syncActiveVariableDrafts() }
        .onChange(of: activeVariable?.id) { _, _ in syncActiveVariableDrafts() }
        .onChange(of: activeVariable?.name) { _, _ in syncActiveVariableDrafts() }
        .confirmationDialog(
            "Switch Variable Source?",
            isPresented: Binding(
                get: { pendingModeSwitch != nil },
                set: { if !$0 { pendingModeSwitch = nil } }
            ),
            titleVisibility: .visible
        ) {
            if let plan = pendingModeSwitch {
                Button("Switch and Clear Fields", role: .destructive) {
                    applyModeSwitch(plan)
                    pendingModeSwitch = nil
                }
                Button("Cancel", role: .cancel) { pendingModeSwitch = nil }
            }
        } message: {
            if let plan = pendingModeSwitch {
                Text(
                    "Switching '\(plan.variableName)' will clear: "
                        + "\(plan.fieldsToClear.joined(separator: ", "))."
                )
            }
        }
        .confirmationDialog(
            "Delete Variable?",
            isPresented: Binding(
                get: { pendingDeleteVariableID != nil },
                set: {
                    if !$0 {
                        pendingDeleteVariableID = nil
                        pendingDeleteImpact = nil
                    }
                }
            ),
            titleVisibility: .visible
        ) {
            if let id = pendingDeleteVariableID {
                Button("Delete Anyway", role: .destructive) {
                    try? session.removeVariableWithDeterministicSelection(id: id)
                    pendingDeleteVariableID = nil
                    pendingDeleteImpact = nil
                    onSessionMutated?()
                }
                Button("Cancel", role: .cancel) {
                    pendingDeleteVariableID = nil
                    pendingDeleteImpact = nil
                }
            }
        } message: {
            if let impact = pendingDeleteImpact {
                Text(deleteImpactSummaryText(for: impact))
            }
        }
    }

    internal var collectionCard: some View {
        DashboardInspectorSectionCard(
            title: "Template Variables",
            subtitle: "Substituted via $name in query and widget filters."
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("New variable name", text: $newVariableName)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("New variable name")
                    .onSubmit { addVariable() }

                Button("Add") { addVariable() }
                    .buttonStyle(.borderedProminent)
                    .disabled(newVariableName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Add variable")
            }

            if let addError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: "name", message: addError)]
                )
            }

            if session.draft.variables.isEmpty {
                Text("No variables declared.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(Array(session.draft.variables.enumerated()), id: \.element.id) { index, variable in
                        variableListRow(variable, at: index)
                    }
                }
            }
        }
    }

    // MARK: - Actions

    internal func addVariable() {
        let candidate = newVariableName.trimmingCharacters(in: .whitespacesAndNewlines)
        if let validationError = DashboardInspectorValidation.validateVariableName(candidate, in: session.draft) {
            addError = validationError.message
            return
        }
        do {
            let id = try session.addVariable(name: candidate, from: .dimension)
            try? session.select(.variable(id))
            newVariableName = ""
            addError = nil
            onSessionMutated?()
        } catch {
            addError = error.localizedDescription
        }
    }

    internal func applyRename(for variable: DashboardVariableDraft) {
        let candidate = renameDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try session.renameVariableSafely(id: variable.id, to: candidate)
            renameError = nil
            onSessionMutated?()
        } catch {
            renameError = error.localizedDescription
        }
    }

    internal func requestModeSwitch(for id: UUID, to targetMode: DashboardVariableMode) {
        guard let plan = session.planVariableModeSwitch(id: id, to: targetMode) else { return }
        if plan.requiresConfirmation {
            pendingModeSwitch = plan
        } else {
            applyModeSwitch(plan)
        }
    }

    internal func applyModeSwitch(_ plan: DashboardVariableModeSwitchPlan) {
        try? session.applyVariableModeSwitch(id: plan.variableID, to: plan.targetMode)
        onSessionMutated?()
    }

    internal func requestDelete(variableID: UUID) {
        guard let impact = session.variableRefactorImpact(id: variableID) else { return }
        if impact.hasReferences || impact.hasWarnings {
            pendingDeleteVariableID = variableID
            pendingDeleteImpact = impact
        } else {
            try? session.removeVariableWithDeterministicSelection(id: variableID)
            onSessionMutated?()
        }
    }

    internal func deleteImpactSummaryText(for impact: DashboardRefactorImpact) -> String {
        var lines: [String] = []
        if !impact.references.isEmpty {
            let locations = impact.references.map { "\($0.displayTitle) (\($0.field))" }.joined(separator: ", ")
            lines.append("Used by: \(locations).")
        }
        if !impact.unknownObjectWarnings.isEmpty {
            lines.append("Unknown objects exist on this board and will not be modified.")
        }
        lines.append("Deleting anyway will leave unresolved $variable diagnostics until updated.")
        return lines.joined(separator: " ")
    }

    internal func syncActiveVariableDrafts() {
        guard let variable = activeVariable else { return }
        renameDraft = variable.name
        renameError = nil
        dimensionDefaultDraft = variable.defaultValue ?? ""
    }
}
