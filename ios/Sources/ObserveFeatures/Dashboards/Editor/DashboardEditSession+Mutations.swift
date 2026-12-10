// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    // MARK: - Board Settings

    /// Rejects any attempt to rename an existing dashboard's immutable storage identifier.
    public func setDashboardName(_ newName: String) throws {
        guard newName == dashboardName else {
            throw DashboardEditError.immutableDashboardName(
                expected: dashboardName,
                attempted: newName
            )
        }
    }

    /// Updates the editable board display title. Repeated writes with the same value are no-ops.
    public func setTitle(_ newTitle: String) throws {
        let validated = try DashboardEditValidation.requireNonEmptyString(
            newTitle,
            entity: .board(field: "title")
        )
        guard validated != draft.title else { return }
        var candidate = draft
        candidate.title = validated
        candidate.rawObject["title"] = .string(validated)
        try commitCandidate(candidate)
    }

    /// Updates or clears the default board project.
    public func setProject(_ newProject: String?) throws {
        let normalized = DashboardEditValidation.normalizeOptionalString(newProject)
        guard normalized != draft.project else { return }
        var candidate = draft
        candidate.project = normalized
        if let normalized {
            candidate.rawObject["project"] = .string(normalized)
        } else {
            candidate.rawObject.removeValue(forKey: "project")
        }
        try commitCandidate(candidate)
    }

    /// Updates or clears the board's default query time range.
    ///
    /// Setting `"1h"` when `range` was omitted in the raw document is an idempotent no-op so
    /// inspector bindings do not silently dirty untouched documents.
    public func setRange(_ newRange: String?) throws {
        let normalized = try DashboardEditValidation.normalizeOptionalDuration(
            newRange,
            entity: .board(field: "range")
        )
        if normalized == draft.range {
            return
        }
        if draft.range == nil, normalized == draft.effectiveRange {
            return
        }
        var candidate = draft
        candidate.range = normalized
        if let normalized {
            candidate.rawObject["range"] = .string(normalized)
        } else {
            candidate.rawObject.removeValue(forKey: "range")
        }
        try commitCandidate(candidate)
    }

    /// Updates or clears the board's auto-refresh interval.
    ///
    /// Setting `"30s"` when `refresh` was omitted in the raw document is an idempotent no-op.
    public func setRefresh(_ newRefresh: String?) throws {
        let normalized = try DashboardEditValidation.normalizeOptionalDuration(
            newRefresh,
            entity: .board(field: "refresh")
        )
        if normalized == draft.refresh {
            return
        }
        if draft.refresh == nil, normalized == draft.effectiveRefresh {
            return
        }
        var candidate = draft
        candidate.refresh = normalized
        if let normalized {
            candidate.rawObject["refresh"] = .string(normalized)
        } else {
            candidate.rawObject.removeValue(forKey: "refresh")
        }
        try commitCandidate(candidate)
    }

    /// Replaces or removes the board's `glance` configuration.
    public func setGlance(_ newGlance: DashboardGlanceDraft?) throws {
        if let newGlance {
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(newGlance.rawObject),
                entity: .glance(field: nil),
                path: "glance"
            )
        }
        guard newGlance != draft.glance else { return }
        var candidate = draft
        candidate.glance = newGlance
        candidate.hasMutatedGlance = true
        if let newGlance {
            candidate.rawObject["glance"] = .object(newGlance.rawObject)
        } else {
            candidate.rawObject.removeValue(forKey: "glance")
        }
        try commitCandidate(candidate)
    }

    /// Transactionally mutates the board's `glance` configuration while preserving any
    /// unrecognized sibling keys inside `glance`.
    public func updateGlance(
        _ mutate: (inout DashboardGlanceMutation) throws -> Void
    ) throws {
        let starting = draft.glance ?? DashboardGlanceDraft()
        var mutation = DashboardGlanceMutation(draft: starting)
        try mutate(&mutation)
        if draft.glance == nil, mutation.draft.rawObject.isEmpty {
            return
        }
        try setGlance(mutation.draft)
    }

    // MARK: - Template Variables

    /// Inserts a new template variable with a fresh ephemeral UUID.
    @discardableResult
    public func addVariable(
        name: String,
        from: DashboardVariableSource? = nil,
        values: [String] = [],
        defaultValue: String? = nil,
        at index: Int? = nil
    ) throws -> UUID {
        let variableID = UUID()
        let validatedName = try DashboardEditValidation.requireIdentifier(
            name,
            entity: .variable(id: variableID, name: name, field: "name")
        )
        let insertionIndex = index ?? draft.variables.count
        guard (0...draft.variables.count).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "variables"),
                reason: "insertion index \(insertionIndex) is out of bounds."
            )
        }

        let newVariable = DashboardVariableDraft(
            id: variableID,
            name: validatedName,
            from: from,
            values: values,
            defaultValue: DashboardEditValidation.normalizeOptionalString(defaultValue)
        )
        var candidate = draft
        candidate.variables.insert(newVariable, at: insertionIndex)
        candidate.hasMutatedVariables = true
        try commitCandidate(candidate)
        return variableID
    }

    /// Transactionally updates a template variable by ephemeral UUID while preserving unknown keys.
    public func updateVariable(
        id: UUID,
        _ mutate: (inout DashboardVariableMutation) throws -> Void
    ) throws {
        guard let index = draft.variables.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .variable(id: id, name: nil, field: nil)
            )
        }
        var mutation = DashboardVariableMutation(draft: draft.variables[index])
        try mutate(&mutation)
        guard mutation.draft != draft.variables[index] else { return }

        var candidate = draft
        candidate.variables[index] = mutation.draft
        candidate.hasMutatedVariables = true
        try commitCandidate(candidate)
    }

    /// Moves a template variable to `destinationIndex` while keeping its ephemeral UUID stable.
    public func moveVariable(id: UUID, toIndex destinationIndex: Int) throws {
        guard let currentIndex = draft.variables.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .variable(id: id, name: nil, field: nil)
            )
        }
        guard (0..<draft.variables.count).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .variable(id: id, name: draft.variables[currentIndex].name, field: nil),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        guard currentIndex != destinationIndex else { return }

        var candidate = draft
        let variable = candidate.variables.remove(at: currentIndex)
        candidate.variables.insert(variable, at: destinationIndex)
        candidate.hasMutatedVariables = true
        try commitCandidate(candidate)
    }

    /// Removes a template variable by ephemeral UUID.
    public func removeVariable(id: UUID) throws {
        guard let index = draft.variables.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .variable(id: id, name: nil, field: nil)
            )
        }
        var candidate = draft
        candidate.variables.remove(at: index)
        candidate.hasMutatedVariables = true
        try commitCandidate(candidate)
    }

    // MARK: - Named Queries

    /// Adds a new named query with a fresh ephemeral UUID, rejecting duplicate query names.
    @discardableResult
    public func addNamedQuery(
        name: String,
        configure: ((inout DashboardNamedQueryMutation) throws -> Void)? = nil
    ) throws -> UUID {
        let queryID = UUID()
        let validatedName = try DashboardEditValidation.requireIdentifier(
            name,
            entity: .namedQuery(id: queryID, name: name, field: "name")
        )
        guard !draft.queries.contains(where: { $0.name == validatedName }) else {
            throw DashboardEditError.duplicateIdentifier(
                entity: .namedQuery(id: queryID, name: validatedName, field: "name"),
                identifier: validatedName
            )
        }

        var mutation = DashboardNamedQueryMutation(draft: DashboardNamedQueryDraft(id: queryID, name: validatedName))
        if let configure {
            try configure(&mutation)
            guard !draft.queries.contains(where: { $0.name == mutation.draft.name }) else {
                throw DashboardEditError.duplicateIdentifier(
                    entity: .namedQuery(id: queryID, name: mutation.draft.name, field: "name"),
                    identifier: mutation.draft.name
                )
            }
        }

        var candidate = draft
        candidate.queries.append(mutation.draft)
        candidate.hasMutatedQueries = true
        try commitCandidate(candidate)
        return queryID
    }

    /// Transactionally updates a named query by ephemeral UUID (including renaming) while
    /// preserving any unrecognized sibling keys in the query object.
    public func updateNamedQuery(
        id: UUID,
        _ mutate: (inout DashboardNamedQueryMutation) throws -> Void
    ) throws {
        guard let index = draft.queries.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .namedQuery(id: id, name: nil, field: nil)
            )
        }
        var mutation = DashboardNamedQueryMutation(draft: draft.queries[index])
        try mutate(&mutation)
        if draft.queries.contains(where: { $0.id != id && $0.name == mutation.draft.name }) {
            throw DashboardEditError.duplicateIdentifier(
                entity: .namedQuery(id: id, name: mutation.draft.name, field: "name"),
                identifier: mutation.draft.name
            )
        }
        guard mutation.draft != draft.queries[index] else { return }

        var candidate = draft
        candidate.queries[index] = mutation.draft
        candidate.hasMutatedQueries = true
        try commitCandidate(candidate)
    }

    /// Removes a named query by ephemeral UUID.
    public func removeNamedQuery(id: UUID) throws {
        guard let index = draft.queries.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .namedQuery(id: id, name: nil, field: nil)
            )
        }
        var candidate = draft
        candidate.queries.remove(at: index)
        candidate.hasMutatedQueries = true
        try commitCandidate(candidate)
    }

    // MARK: - Named Formulas

    /// Adds a new named formula with a fresh ephemeral UUID, rejecting duplicate formula names.
    @discardableResult
    public func addNamedFormula(name: String, expression: String) throws -> UUID {
        let formulaID = UUID()
        let validatedName = try DashboardEditValidation.requireIdentifier(
            name,
            entity: .namedFormula(id: formulaID, name: name, field: "name")
        )
        guard !draft.formulas.contains(where: { $0.name == validatedName }) else {
            throw DashboardEditError.duplicateIdentifier(
                entity: .namedFormula(id: formulaID, name: validatedName, field: "name"),
                identifier: validatedName
            )
        }
        var candidate = draft
        candidate.formulas.append(
            DashboardNamedFormulaDraft(id: formulaID, name: validatedName, expression: expression)
        )
        candidate.hasMutatedFormulas = true
        try commitCandidate(candidate)
        return formulaID
    }

    /// Updates a named formula's name and/or expression by ephemeral UUID.
    public func updateNamedFormula(
        id: UUID,
        name: String? = nil,
        expression: String? = nil
    ) throws {
        guard let index = draft.formulas.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .namedFormula(id: id, name: nil, field: nil)
            )
        }
        var updated = draft.formulas[index]
        if let name {
            let validatedName = try DashboardEditValidation.requireIdentifier(
                name,
                entity: .namedFormula(id: id, name: updated.name, field: "name")
            )
            if draft.formulas.contains(where: { $0.id != id && $0.name == validatedName }) {
                throw DashboardEditError.duplicateIdentifier(
                    entity: .namedFormula(id: id, name: validatedName, field: "name"),
                    identifier: validatedName
                )
            }
            updated.name = validatedName
        }
        if let expression {
            updated.expression = expression
        }
        guard updated != draft.formulas[index] else { return }

        var candidate = draft
        candidate.formulas[index] = updated
        candidate.hasMutatedFormulas = true
        try commitCandidate(candidate)
    }

    /// Removes a named formula by ephemeral UUID.
    public func removeNamedFormula(id: UUID) throws {
        guard let index = draft.formulas.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .namedFormula(id: id, name: nil, field: nil)
            )
        }
        var candidate = draft
        candidate.formulas.remove(at: index)
        candidate.hasMutatedFormulas = true
        try commitCandidate(candidate)
    }
}
