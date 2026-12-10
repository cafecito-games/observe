// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Persistent right-inspector view for board-scoped named formulas with `#238` live rune-span
/// diagnostics, cycle-safe completions, dependency/cycle summaries, safe rename, and delete impact.
@MainActor
public struct DashboardNamedFormulaInspectorView: View {
    public let session: DashboardEditSession
    public let selectedFormulaID: UUID?
    public let focusedTarget: DashboardInspectorFieldTarget?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let onSessionMutated: (() -> Void)?

    @State internal var newFormulaName: String = ""
    @State internal var addError: String?
    @State internal var renameDraft: String = ""
    @State internal var renameError: String?
    @State internal var pendingDeleteFormulaID: UUID?
    @State internal var pendingDeleteImpact: DashboardRefactorImpact?

    public init(
        session: DashboardEditSession,
        selectedFormulaID: UUID? = nil,
        focusedTarget: DashboardInspectorFieldTarget? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        onSessionMutated: (() -> Void)? = nil
    ) {
        self.session = session
        self.selectedFormulaID = selectedFormulaID
        self.focusedTarget = focusedTarget
        self.serverDiagnostics = serverDiagnostics
        self.onSessionMutated = onSessionMutated
    }

    internal var sortedFormulas: [DashboardNamedFormulaDraft] {
        session.draft.formulas.sorted { $0.name < $1.name }
    }

    internal var activeFormula: DashboardNamedFormulaDraft? {
        if let selectedFormulaID, let found = session.namedFormula(id: selectedFormulaID) {
            return found
        }
        if case .namedFormula(let id) = session.selection {
            return session.namedFormula(id: id)
        }
        return sortedFormulas.first
    }

    public var body: some View {
        let referenceIndex = session.makeReferenceIndex()

        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            collectionCard
            if let formula = activeFormula {
                detailCard(for: formula, referenceIndex: referenceIndex)
            }
        }
        .onAppear { syncDrafts() }
        .onChange(of: activeFormula?.id) { _, _ in syncDrafts() }
        .onChange(of: activeFormula?.name) { _, _ in syncDrafts() }
        .confirmationDialog(
            "Delete Named Formula?",
            isPresented: Binding(
                get: { pendingDeleteFormulaID != nil },
                set: {
                    if !$0 {
                        pendingDeleteFormulaID = nil
                        pendingDeleteImpact = nil
                    }
                }
            ),
            titleVisibility: .visible
        ) {
            if let id = pendingDeleteFormulaID {
                Button("Delete Anyway", role: .destructive) {
                    try? session.removeNamedFormulaWithDeterministicSelection(id: id)
                    pendingDeleteFormulaID = nil
                    pendingDeleteImpact = nil
                    onSessionMutated?()
                }
                Button("Cancel", role: .cancel) {
                    pendingDeleteFormulaID = nil
                    pendingDeleteImpact = nil
                }
            }
        } message: {
            if let impact = pendingDeleteImpact {
                Text(deleteSummary(for: impact))
            }
        }
    }

    // MARK: - Actions

    internal func addFormula() {
        let candidate = newFormulaName.trimmingCharacters(in: .whitespacesAndNewlines)
        if let err = DashboardInspectorValidation.validateSharedQueryOrFormulaName(
            candidate,
            kind: .formula,
            in: session.draft
        ) {
            addError = err.message
            return
        }
        let starterExpression = session.draft.queries.sorted { $0.name < $1.name }.first?.name ?? ""
        do {
            let id = try session.addNamedFormula(name: candidate, expression: starterExpression)
            try? session.select(.namedFormula(id))
            newFormulaName = ""
            addError = nil
            onSessionMutated?()
        } catch {
            addError = error.localizedDescription
        }
    }

    internal func applyRename(for formula: DashboardNamedFormulaDraft) {
        let candidate = renameDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try session.renameNamedFormulaSafely(id: formula.id, to: candidate)
            renameError = nil
            onSessionMutated?()
        } catch {
            renameError = error.localizedDescription
        }
    }

    internal func requestDelete(formulaID: UUID) {
        guard let impact = session.namedFormulaRefactorImpact(id: formulaID) else { return }
        if impact.hasReferences || impact.hasWarnings {
            pendingDeleteFormulaID = formulaID
            pendingDeleteImpact = impact
        } else {
            try? session.removeNamedFormulaWithDeterministicSelection(id: formulaID)
            onSessionMutated?()
        }
    }

    internal func deleteSummary(for impact: DashboardRefactorImpact) -> String {
        var parts: [String] = []
        if !impact.references.isEmpty {
            let refs = impact.references.map { "\($0.displayTitle) (\($0.field))" }.joined(separator: ", ")
            parts.append("Referenced by: \(refs).")
        }
        if impact.hasWarnings {
            parts.append("Unknown objects exist on this board and will not be modified.")
        }
        parts.append("Deleting anyway leaves unresolved-reference diagnostics until updated.")
        return parts.joined(separator: " ")
    }

    internal func syncDrafts() {
        guard let formula = activeFormula else { return }
        renameDraft = formula.name
        renameError = nil
    }
}
