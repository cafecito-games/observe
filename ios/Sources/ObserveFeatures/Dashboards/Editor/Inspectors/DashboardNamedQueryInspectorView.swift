// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Persistent right-inspector view for board-scoped named queries (sorted display, source-aware
/// metrics/logs controls, safe token-aware rename, confirmed source switch, and delete impact).
@MainActor
public struct DashboardNamedQueryInspectorView: View {
    public let session: DashboardEditSession
    public let selectedQueryID: UUID?
    public let focusedTarget: DashboardInspectorFieldTarget?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let onSessionMutated: (() -> Void)?

    @State internal var newQueryName: String = ""
    @State internal var addError: String?
    @State internal var renameDraft: String = ""
    @State internal var renameError: String?
    @State internal var stepDraft: String = ""
    @State internal var stepError: String?
    @State internal var rangeDraft: String = ""
    @State internal var rangeError: String?
    @State internal var pendingSourceSwitch: DashboardNamedQuerySourceSwitchPlan?
    @State internal var pendingDeleteQueryID: UUID?
    @State internal var pendingDeleteImpact: DashboardRefactorImpact?

    public init(
        session: DashboardEditSession,
        selectedQueryID: UUID? = nil,
        focusedTarget: DashboardInspectorFieldTarget? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        onSessionMutated: (() -> Void)? = nil
    ) {
        self.session = session
        self.selectedQueryID = selectedQueryID
        self.focusedTarget = focusedTarget
        self.serverDiagnostics = serverDiagnostics
        self.onSessionMutated = onSessionMutated
    }

    internal var sortedQueries: [DashboardNamedQueryDraft] {
        session.draft.queries.sorted { $0.name < $1.name }
    }

    internal var activeQuery: DashboardNamedQueryDraft? {
        if let selectedQueryID, let found = session.namedQuery(id: selectedQueryID) {
            return found
        }
        if case .namedQuery(let id) = session.selection {
            return session.namedQuery(id: id)
        }
        return sortedQueries.first
    }

    public var body: some View {
        let referenceIndex = session.makeReferenceIndex()

        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            collectionCard
            if let query = activeQuery {
                detailCard(for: query, referenceIndex: referenceIndex)
            }
        }
        .onAppear { syncDrafts() }
        .onChange(of: activeQuery?.id) { _, _ in syncDrafts() }
        .onChange(of: activeQuery?.name) { _, _ in syncDrafts() }
        .confirmationDialog(
            "Switch Query Source?",
            isPresented: Binding(
                get: { pendingSourceSwitch != nil },
                set: { if !$0 { pendingSourceSwitch = nil } }
            ),
            titleVisibility: .visible
        ) {
            if let plan = pendingSourceSwitch {
                Button("Switch and Clear Incompatible Fields", role: .destructive) {
                    try? session.applyNamedQuerySourceSwitch(id: plan.queryID, to: plan.targetSource)
                    pendingSourceSwitch = nil
                    onSessionMutated?()
                }
                Button("Cancel", role: .cancel) { pendingSourceSwitch = nil }
            }
        } message: {
            if let plan = pendingSourceSwitch {
                Text(
                    "Switching '\(plan.queryName)' to \(plan.targetSource.rawValue) will clear: "
                        + "\(plan.fieldsToClear.joined(separator: ", "))."
                )
            }
        }
        .confirmationDialog(
            "Delete Named Query?",
            isPresented: Binding(
                get: { pendingDeleteQueryID != nil },
                set: {
                    if !$0 {
                        pendingDeleteQueryID = nil
                        pendingDeleteImpact = nil
                    }
                }
            ),
            titleVisibility: .visible
        ) {
            if let id = pendingDeleteQueryID {
                Button("Delete Anyway", role: .destructive) {
                    try? session.removeNamedQueryWithDeterministicSelection(id: id)
                    pendingDeleteQueryID = nil
                    pendingDeleteImpact = nil
                    onSessionMutated?()
                }
                Button("Cancel", role: .cancel) {
                    pendingDeleteQueryID = nil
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

    internal func addQuery() {
        let candidate = newQueryName.trimmingCharacters(in: .whitespacesAndNewlines)
        if let err = DashboardInspectorValidation.validateSharedQueryOrFormulaName(
            candidate,
            kind: .query,
            in: session.draft
        ) {
            addError = err.message
            return
        }
        do {
            let id = try session.addNamedQuery(name: candidate) { $0.setSource(.metrics) }
            try? session.select(.namedQuery(id))
            newQueryName = ""
            addError = nil
            onSessionMutated?()
        } catch {
            addError = error.localizedDescription
        }
    }

    internal func applyRename(for query: DashboardNamedQueryDraft) {
        let candidate = renameDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try session.renameNamedQuerySafely(id: query.id, to: candidate)
            renameError = nil
            onSessionMutated?()
        } catch {
            renameError = error.localizedDescription
        }
    }

    internal func requestSourceSwitch(for id: UUID, to targetSource: DashboardQuerySource) {
        guard let plan = session.planNamedQuerySourceSwitch(id: id, to: targetSource) else { return }
        if plan.requiresConfirmation {
            pendingSourceSwitch = plan
        } else {
            try? session.applyNamedQuerySourceSwitch(id: id, to: targetSource)
            onSessionMutated?()
        }
    }

    internal func requestDelete(queryID: UUID) {
        guard let impact = session.namedQueryRefactorImpact(id: queryID) else { return }
        if impact.hasReferences || impact.hasWarnings {
            pendingDeleteQueryID = queryID
            pendingDeleteImpact = impact
        } else {
            try? session.removeNamedQueryWithDeterministicSelection(id: queryID)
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

    internal func commitDuration(
        _ text: String,
        errorBinding: Binding<String?>,
        commit: (String?) -> Void
    ) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            errorBinding.wrappedValue = nil
            commit(nil)
            onSessionMutated?()
            return
        }
        guard DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            errorBinding.wrappedValue = "Must be a positive Go duration (for example, 1m or 1h)."
            return
        }
        errorBinding.wrappedValue = nil
        commit(trimmed)
        onSessionMutated?()
    }

    internal func syncDrafts() {
        guard let query = activeQuery else { return }
        renameDraft = query.name
        renameError = nil
        stepDraft = query.step ?? ""
        stepError = nil
        rangeDraft = query.range ?? ""
        rangeError = nil
    }
}

extension DashboardNamedQueryInspectorView {
    internal var collectionCard: some View {
        DashboardInspectorSectionCard(
            title: "Named Queries",
            subtitle: "Reusable metric and log queries referenced by widgets and formulas."
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                TextField("New query name", text: $newQueryName)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("New named query name")
                    .onSubmit { addQuery() }

                Button("Add") { addQuery() }
                    .buttonStyle(.borderedProminent)
                    .disabled(newQueryName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Add named query")
            }

            if let addError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: "name", message: addError)]
                )
            }

            if sortedQueries.isEmpty {
                Text("No named queries declared.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(sortedQueries) { query in
                        queryListRow(query)
                    }
                }
            }
        }
    }

    private func queryListRow(_ query: DashboardNamedQueryDraft) -> some View {
        let isSelected = activeQuery?.id == query.id
        return HStack(spacing: ObserveSpacing.xs) {
            Button {
                try? session.select(.namedQuery(query.id))
            } label: {
                HStack {
                    Text(query.name)
                        .font(ObserveTypography.code)
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textPrimary)
                    Spacer(minLength: 0)
                    Text((query.source ?? .metrics).rawValue)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Select named query \(query.name)")

            Button(role: .destructive) {
                requestDelete(queryID: query.id)
            } label: {
                Image(systemName: "trash").font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Delete named query \(query.name)")
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(
            isSelected ? ObserveColors.surfaceSelected : ObserveColors.surfaceControl,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
    }
}
