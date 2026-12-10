// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// One global local validation issue aggregated across the active ``DashboardEditSession`` and
/// any control-local uncommitted inspector draft errors (`#245` / `#246`).
public struct DashboardLocalBlockingIssue: Sendable, Hashable, Identifiable {
    public let id: String
    public let selection: DashboardEditSelection
    public let field: String?
    public let message: String

    public init(
        selection: DashboardEditSelection,
        field: String? = nil,
        message: String
    ) {
        self.selection = selection
        self.field = field
        self.message = message
        self.id = "\(selection):\(field ?? ""):\(message)"
    }
}

/// Pure global local validator that aggregates every blocking local error across the entire
/// working draft (board, glance, variables, named queries, named formulas, widgets, compilation
/// errors, and control-local uncommitted drafts) to gate Save Local and Publish.
public enum DashboardGlobalLocalValidator: Sendable {
    /// Evaluates all blocking local errors on `session` plus any control-local uncommitted drafts.
    @MainActor
    public static func blockingIssues(
        for session: DashboardEditSession,
        uncommittedControlErrors: [DashboardEditSelection: String] = [:]
    ) -> [DashboardLocalBlockingIssue] {
        var issues: [DashboardLocalBlockingIssue] = []
        let draft = session.draft
        let referenceIndex = session.makeReferenceIndex()

        appendCompilationAndControlIssues(
            for: session,
            uncommittedControlErrors: uncommittedControlErrors,
            into: &issues
        )
        appendBoardAndVariableIssues(draft: draft, into: &issues)
        appendQueryAndFormulaIssues(draft: draft, referenceIndex: referenceIndex, into: &issues)
        appendWidgetIssues(draft: draft, referenceIndex: referenceIndex, into: &issues)
        return issues
    }

    @MainActor
    private static func appendCompilationAndControlIssues(
        for session: DashboardEditSession,
        uncommittedControlErrors: [DashboardEditSelection: String],
        into issues: inout [DashboardLocalBlockingIssue]
    ) {
        if let compilationError = session.lastCompilationError {
            issues.append(
                DashboardLocalBlockingIssue(
                    selection: selection(for: compilationError.offendingEntity, in: session.draft),
                    field: compilationError.offendingEntity?.field,
                    message: compilationError.localizedDescription
                )
            )
        }
        let sortedUncommitted = uncommittedControlErrors.sorted {
            String(describing: $0.key) < String(describing: $1.key)
        }
        for (selection, message) in sortedUncommitted {
            let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                issues.append(DashboardLocalBlockingIssue(selection: selection, field: nil, message: trimmed))
            }
        }
    }

    private static func appendBoardAndVariableIssues(
        draft: DashboardDocumentDraft,
        into issues: inout [DashboardLocalBlockingIssue]
    ) {
        for diagnostic in DashboardInspectorValidation.validateBoard(draft) where diagnostic.severity == .error {
            issues.append(
                DashboardLocalBlockingIssue(selection: .board, field: diagnostic.field, message: diagnostic.message)
            )
        }
        for variable in draft.variables {
            for diagnostic in DashboardInspectorValidation.validateVariable(variable, in: draft)
            where diagnostic.severity == .error {
                issues.append(
                    DashboardLocalBlockingIssue(
                        selection: .variable(variable.id),
                        field: diagnostic.field,
                        message: diagnostic.message
                    )
                )
            }
        }
    }

    private static func appendQueryAndFormulaIssues(
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into issues: inout [DashboardLocalBlockingIssue]
    ) {
        for query in draft.queries {
            for diagnostic in DashboardInspectorValidation.validateNamedQuery(
                query,
                in: draft,
                referenceIndex: referenceIndex
            ) where diagnostic.severity == .error {
                issues.append(
                    DashboardLocalBlockingIssue(
                        selection: .namedQuery(query.id),
                        field: diagnostic.field,
                        message: diagnostic.message
                    )
                )
            }
        }
        for formula in draft.formulas {
            if let nameError = DashboardInspectorValidation.validateSharedQueryOrFormulaName(
                formula.name,
                kind: .formula,
                excludingFormulaID: formula.id,
                in: draft
            ) {
                issues.append(
                    DashboardLocalBlockingIssue(
                        selection: .namedFormula(formula.id),
                        field: nameError.field,
                        message: nameError.message
                    )
                )
            }
            let analysis = DashboardFormulaLinter.analyze(
                formula.expression,
                symbols: referenceIndex.formulaSymbols,
                editingFormulaName: formula.name
            )
            for formulaDiagnostic in analysis.diagnostics {
                issues.append(
                    DashboardLocalBlockingIssue(
                        selection: .namedFormula(formula.id),
                        field: "expression",
                        message: formulaDiagnostic.message
                    )
                )
            }
        }
    }

    private static func appendWidgetIssues(
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into issues: inout [DashboardLocalBlockingIssue]
    ) {
        for section in draft.sections {
            for row in section.rows {
                for widget in row.widgets {
                    for diagnostic in DashboardWidgetDescriptorMatrix.validateWidget(
                        widget,
                        in: draft,
                        referenceIndex: referenceIndex
                    ) where diagnostic.severity == .error {
                        issues.append(
                            DashboardLocalBlockingIssue(
                                selection: .widget(widget.id),
                                field: diagnostic.field,
                                message: diagnostic.message
                            )
                        )
                    }
                }
            }
        }
    }

    @MainActor
    private static func selection(
        for entity: DashboardEditEntityRef?,
        in draft: DashboardDocumentDraft
    ) -> DashboardEditSelection {
        guard let entity else { return .board }
        switch entity {
        case .board, .glance:
            return .board
        case .variable(let id, _, _):
            return draft.variables.contains(where: { $0.id == id }) ? .variable(id) : .board
        case .namedQuery(let id, _, _):
            return draft.queries.contains(where: { $0.id == id }) ? .namedQuery(id) : .board
        case .namedFormula(let id, _, _):
            return draft.formulas.contains(where: { $0.id == id }) ? .namedFormula(id) : .board
        case .section(let id, _, _):
            return draft.sections.contains(where: { $0.id == id }) ? .section(id) : .board
        case .row(let id, _, _, _):
            return DashboardEditSession.location(forRowID: id, in: draft) != nil ? .row(id) : .board
        case .widget(let id, _, _):
            return DashboardEditSession.location(forWidgetID: id, in: draft) != nil ? .widget(id) : .board
        }
    }
}
