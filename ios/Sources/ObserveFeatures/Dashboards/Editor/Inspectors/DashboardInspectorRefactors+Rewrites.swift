// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    // MARK: - Named Query Impact, Rename, Source Switch, and Delete

    public func namedQueryRefactorImpact(id: UUID) -> DashboardRefactorImpact? {
        guard let query = namedQuery(id: id) else { return nil }
        let index = makeReferenceIndex()
        return DashboardRefactorImpact(
            entityName: query.name,
            references: index.references(toNamedQuery: query.name),
            unknownObjectWarnings: index.unknownObjectWarnings,
            unparsableFormulas: index.unparsableFormulas
        )
    }

    /// Atomically renames a named query, updating exact widget `query` fields and AST-parsed formula
    /// identifier tokens. Rejects the entire refactor before mutating anything if any formula is unparsable.
    public func renameNamedQuerySafely(id: UUID, to newName: String) throws {
        guard let queryIndex = draft.queries.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(entity: .namedQuery(id: id, name: nil, field: "name"))
        }
        let oldName = draft.queries[queryIndex].name
        guard newName != oldName else { return }
        if let diagnostic = DashboardInspectorValidation.validateSharedQueryOrFormulaName(
            newName,
            kind: .query,
            excludingQueryID: id,
            in: draft
        ) {
            throw DashboardInspectorRefactorError.invalidName(diagnostic.message)
        }

        let referenceIndex = makeReferenceIndex()
        if !referenceIndex.unparsableFormulas.isEmpty {
            throw DashboardInspectorRefactorError.unparsableFormulas(referenceIndex.unparsableFormulas)
        }

        var candidate = draft
        candidate.queries[queryIndex].name = newName
        candidate.hasMutatedQueries = true

        try Self.rewriteQueryAndFormulaReferences(
            in: &candidate,
            oldName: oldName,
            newName: newName,
            rewriteWidgetQueryField: true
        )
        try commitCandidate(candidate, preferredSelection: .namedQuery(id))
    }

    public func planNamedQuerySourceSwitch(
        id: UUID,
        to targetSource: DashboardQuerySource
    ) -> DashboardNamedQuerySourceSwitchPlan? {
        guard let query = namedQuery(id: id) else { return nil }
        var fieldsToClear: [String] = []
        switch targetSource {
        case .logs:
            if let metric = query.metric, !metric.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                fieldsToClear.append("metric")
            }
            if query.aggregation != nil { fieldsToClear.append("agg") }
            if !query.groupBy.isEmpty { fieldsToClear.append("group_by") }
            if let top = query.top, top != 0 { fieldsToClear.append("top") }
        case .metrics:
            if let search = query.search, !search.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                fieldsToClear.append("q")
            }
            if !query.levels.isEmpty { fieldsToClear.append("levels") }
        }
        return DashboardNamedQuerySourceSwitchPlan(
            queryID: id,
            queryName: query.name,
            targetSource: targetSource,
            fieldsToClear: fieldsToClear
        )
    }

    public func applyNamedQuerySourceSwitch(
        id: UUID,
        to targetSource: DashboardQuerySource
    ) throws {
        try updateNamedQuery(id: id) { mutation in
            mutation.setSource(targetSource)
            switch targetSource {
            case .logs:
                mutation.setMetric(nil)
                mutation.setAggregation(nil)
                mutation.setGroupBy([])
                try mutation.setTop(nil)
            case .metrics:
                mutation.setSearch(nil)
                mutation.setLevels([])
            }
        }
    }

    public func removeNamedQueryWithDeterministicSelection(id: UUID) throws {
        let sortedQueries = draft.queries.sorted { $0.name < $1.name }
        guard let sortedIndex = sortedQueries.firstIndex(where: { $0.id == id }),
            let rawIndex = draft.queries.firstIndex(where: { $0.id == id })
        else {
            throw DashboardEditError.entityNotFound(entity: .namedQuery(id: id, name: nil, field: nil))
        }

        let nextSelection: DashboardEditSelection = {
            guard selection == .namedQuery(id) else { return selection }
            if sortedIndex + 1 < sortedQueries.count {
                return .namedQuery(sortedQueries[sortedIndex + 1].id)
            }
            if sortedIndex > 0 {
                return .namedQuery(sortedQueries[sortedIndex - 1].id)
            }
            return .board
        }()

        var candidate = draft
        candidate.queries.remove(at: rawIndex)
        candidate.hasMutatedQueries = true
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    // MARK: - Named Formula Impact, Rename, and Delete

    public func namedFormulaRefactorImpact(id: UUID) -> DashboardRefactorImpact? {
        guard let formula = namedFormula(id: id) else { return nil }
        let index = makeReferenceIndex()
        return DashboardRefactorImpact(
            entityName: formula.name,
            references: index.references(toNamedFormula: formula.name),
            unknownObjectWarnings: index.unknownObjectWarnings,
            unparsableFormulas: index.unparsableFormulas
        )
    }

    /// Atomically renames a named formula and rewrites exact identifier tokens across other named
    /// formulas and widget formulas. Fails closed without mutation if any formula is unparsable.
    public func renameNamedFormulaSafely(id: UUID, to newName: String) throws {
        guard let formulaIndex = draft.formulas.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(entity: .namedFormula(id: id, name: nil, field: "name"))
        }
        let oldName = draft.formulas[formulaIndex].name
        guard newName != oldName else { return }
        if let diagnostic = DashboardInspectorValidation.validateSharedQueryOrFormulaName(
            newName,
            kind: .formula,
            excludingFormulaID: id,
            in: draft
        ) {
            throw DashboardInspectorRefactorError.invalidName(diagnostic.message)
        }

        let referenceIndex = makeReferenceIndex()
        if !referenceIndex.unparsableFormulas.isEmpty {
            throw DashboardInspectorRefactorError.unparsableFormulas(referenceIndex.unparsableFormulas)
        }

        var candidate = draft
        candidate.formulas[formulaIndex].name = newName
        candidate.hasMutatedFormulas = true

        try Self.rewriteQueryAndFormulaReferences(
            in: &candidate,
            oldName: oldName,
            newName: newName,
            rewriteWidgetQueryField: false
        )
        try commitCandidate(candidate, preferredSelection: .namedFormula(id))
    }

    public func removeNamedFormulaWithDeterministicSelection(id: UUID) throws {
        let sortedFormulas = draft.formulas.sorted { $0.name < $1.name }
        guard let sortedIndex = sortedFormulas.firstIndex(where: { $0.id == id }),
            let rawIndex = draft.formulas.firstIndex(where: { $0.id == id })
        else {
            throw DashboardEditError.entityNotFound(entity: .namedFormula(id: id, name: nil, field: nil))
        }

        let nextSelection: DashboardEditSelection = {
            guard selection == .namedFormula(id) else { return selection }
            if sortedIndex + 1 < sortedFormulas.count {
                return .namedFormula(sortedFormulas[sortedIndex + 1].id)
            }
            if sortedIndex > 0 {
                return .namedFormula(sortedFormulas[sortedIndex - 1].id)
            }
            return .board
        }()

        var candidate = draft
        candidate.formulas.remove(at: rawIndex)
        candidate.hasMutatedFormulas = true
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    // MARK: - Internal Rewrite Helpers

    internal static func rewriteVariableTokens(
        in candidate: inout DashboardDocumentDraft,
        oldName: String,
        newName: String
    ) {
        rewriteBoardProjectVariable(in: &candidate, oldName: oldName, newName: newName)
        rewriteNamedQueryVariables(in: &candidate, oldName: oldName, newName: newName)
        rewriteWidgetVariables(in: &candidate, oldName: oldName, newName: newName)
    }

    private static func rewriteBoardProjectVariable(
        in candidate: inout DashboardDocumentDraft,
        oldName: String,
        newName: String
    ) {
        guard let project = candidate.project else { return }
        let rewritten = DashboardInspectorReferenceIndex.replaceVariableReferences(
            in: project,
            oldName: oldName,
            newName: newName
        )
        if rewritten != project {
            candidate.project = rewritten
            candidate.rawObject["project"] = .string(rewritten)
        }
    }

    private static func rewriteNamedQueryVariables(
        in candidate: inout DashboardDocumentDraft,
        oldName: String,
        newName: String
    ) {
        for queryIndex in candidate.queries.indices {
            var mutation = DashboardNamedQueryMutation(draft: candidate.queries[queryIndex])
            if let project = mutation.project {
                mutation.setProject(
                    DashboardInspectorReferenceIndex.replaceVariableReferences(
                        in: project,
                        oldName: oldName,
                        newName: newName
                    )
                )
            }
            if let search = mutation.search {
                mutation.setSearch(
                    DashboardInspectorReferenceIndex.replaceVariableReferences(
                        in: search,
                        oldName: oldName,
                        newName: newName
                    )
                )
            }
            if !mutation.whereFilters.isEmpty {
                var updatedWhere = mutation.whereFilters
                for (key, value) in mutation.whereFilters {
                    updatedWhere[key] = DashboardInspectorReferenceIndex.replaceVariableReferences(
                        in: value,
                        oldName: oldName,
                        newName: newName
                    )
                }
                mutation.setWhereFilters(updatedWhere)
            }
            if mutation.draft != candidate.queries[queryIndex] {
                candidate.queries[queryIndex] = mutation.draft
                candidate.hasMutatedQueries = true
            }
        }
    }

    private static func rewriteWidgetVariables(
        in candidate: inout DashboardDocumentDraft,
        oldName: String,
        newName: String
    ) {
        for sectionIndex in candidate.sections.indices {
            for rowIndex in candidate.sections[sectionIndex].rows.indices {
                for widgetIndex in candidate.sections[sectionIndex].rows[rowIndex].widgets.indices {
                    let widget = candidate.sections[sectionIndex].rows[rowIndex].widgets[widgetIndex]
                    guard widget.isConfigurable else { continue }
                    var mutation = DashboardKnownWidgetMutation(draft: widget)
                    rewriteSingleWidgetVariables(in: &mutation, oldName: oldName, newName: newName)
                    candidate.sections[sectionIndex].rows[rowIndex].widgets[widgetIndex] = mutation.draft
                }
            }
        }
    }

    private static func rewriteSingleWidgetVariables(
        in mutation: inout DashboardKnownWidgetMutation,
        oldName: String,
        newName: String
    ) {
        let replace: (String?) -> String? = { value in
            value.map {
                DashboardInspectorReferenceIndex.replaceVariableReferences(
                    in: $0,
                    oldName: oldName,
                    newName: newName
                )
            }
        }
        mutation.setProject(replace(mutation.widget.project))
        mutation.setService(replace(mutation.widget.service))
        mutation.setRelease(replace(mutation.widget.release))
        mutation.setEnvironment(replace(mutation.widget.environment))
        mutation.setOperation(replace(mutation.widget.operation))
        mutation.setName(replace(mutation.widget.name))
        mutation.setSearch(replace(mutation.widget.search))
        mutation.setRuleset(replace(mutation.widget.ruleset))
        if !mutation.widget.whereFilters.isEmpty {
            let updatedWhere = mutation.widget.whereFilters.mapValues {
                DashboardInspectorReferenceIndex.replaceVariableReferences(
                    in: $0,
                    oldName: oldName,
                    newName: newName
                )
            }
            mutation.setWhereFilters(updatedWhere)
        }
    }

    internal static func rewriteQueryAndFormulaReferences(
        in candidate: inout DashboardDocumentDraft,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws {
        for formulaIndex in candidate.formulas.indices {
            let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                in: candidate.formulas[formulaIndex].expression,
                from: oldName,
                to: newName
            )
            if rewritten != candidate.formulas[formulaIndex].expression {
                candidate.formulas[formulaIndex].expression = rewritten
                candidate.hasMutatedFormulas = true
            }
        }

        for sectionIndex in candidate.sections.indices {
            for rowIndex in candidate.sections[sectionIndex].rows.indices {
                for widgetIndex in candidate.sections[sectionIndex].rows[rowIndex].widgets.indices {
                    let widget = candidate.sections[sectionIndex].rows[rowIndex].widgets[widgetIndex]
                    guard widget.isConfigurable else { continue }
                    candidate.sections[sectionIndex].rows[rowIndex].widgets[widgetIndex] =
                        try rewriteWidgetQueryAndFormulaReferences(
                            widget,
                            oldName: oldName,
                            newName: newName,
                            rewriteWidgetQueryField: rewriteWidgetQueryField
                        )
                }
            }
        }
    }

    private static func rewriteWidgetQueryAndFormulaReferences(
        _ widget: DashboardWidgetDraft,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws -> DashboardWidgetDraft {
        var mutation = DashboardKnownWidgetMutation(draft: widget)
        if rewriteWidgetQueryField {
            if widget.query == oldName { mutation.setQuery(newName) }
            if widget.xQuery == oldName { mutation.setXQuery(newName) }
            if widget.yQuery == oldName { mutation.setYQuery(newName) }
        }
        if rewriteWidgetQueryField {
            try rewriteWidgetAnnotations(in: &mutation, widget: widget, oldName: oldName, newName: newName)
        }
        if let formulaText = widget.formula, !formulaText.isEmpty {
            let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                in: formulaText, from: oldName, to: newName
            )
            if rewritten != formulaText { mutation.setFormula(rewritten) }
        }
        if !widget.bindings.isEmpty {
            try rewriteDiagramBindingReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        if !widget.columns.isEmpty {
            try rewriteTableColumnReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        if !widget.steps.isEmpty {
            try rewriteFunnelStepReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        return mutation.draft
    }
}
