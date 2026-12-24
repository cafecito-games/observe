// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Summary of references and opaque unknown objects disclosed before renaming or deleting a
/// variable, named query, or named formula.
public struct DashboardRefactorImpact: Sendable, Hashable {
    public let entityName: String
    public let references: [DashboardReferenceOccurrence]
    public let unknownObjectWarnings: [DashboardUnknownObjectWarning]
    public let unparsableFormulas: [DashboardUnparsableFormulaLocation]

    public var hasReferences: Bool { !references.isEmpty }
    public var hasWarnings: Bool { !unknownObjectWarnings.isEmpty }
    public var isBlockedByUnparsableFormulas: Bool { !unparsableFormulas.isEmpty }

    /// `true` when deleting this entity must ask for explicit confirmation because known references,
    /// unparsable formulas that cannot be inspected for references, or opaque unknown objects exist.
    public var requiresDeleteConfirmation: Bool {
        hasReferences || hasWarnings || isBlockedByUnparsableFormulas
    }

    /// Human-readable disclosure summary presented before confirming a potentially destructive delete.
    public func deleteConfirmationSummary(
        referencePrefix: String = "Referenced by",
        orphanedDiagnosticMessage: String = "Deleting anyway leaves unresolved-reference diagnostics until updated."
    ) -> String {
        var parts: [String] = []
        if !references.isEmpty {
            let refs = references.map { "\($0.displayTitle) (\($0.field))" }.joined(separator: ", ")
            parts.append("\(referencePrefix): \(refs).")
        }
        if !unparsableFormulas.isEmpty {
            let locations = unparsableFormulas.map(\.displayTitle).joined(separator: ", ")
            parts.append(
                "Unparsable formulas could not be checked for references: \(locations)."
            )
        }
        if hasWarnings {
            parts.append("Unknown objects exist on this board and will not be modified.")
        }
        parts.append(orphanedDiagnosticMessage)
        return parts.joined(separator: " ")
    }

    public init(
        entityName: String,
        references: [DashboardReferenceOccurrence],
        unknownObjectWarnings: [DashboardUnknownObjectWarning],
        unparsableFormulas: [DashboardUnparsableFormulaLocation] = []
    ) {
        self.entityName = entityName
        self.references = references
        self.unknownObjectWarnings = unknownObjectWarnings
        self.unparsableFormulas = unparsableFormulas
    }
}

/// Planned named-query source switch disclosing populated incompatible fields to be cleared.
public struct DashboardNamedQuerySourceSwitchPlan: Sendable, Hashable {
    public let queryID: UUID
    public let queryName: String
    public let targetSource: DashboardQuerySource
    public let fieldsToClear: [String]

    public var requiresConfirmation: Bool { !fieldsToClear.isEmpty }

    public init(
        queryID: UUID,
        queryName: String,
        targetSource: DashboardQuerySource,
        fieldsToClear: [String]
    ) {
        self.queryID = queryID
        self.queryName = queryName
        self.targetSource = targetSource
        self.fieldsToClear = fieldsToClear
    }
}

/// Variable source mode enforcing mutual exclusion between `from: dimension` and explicit `values`.
public enum DashboardVariableMode: String, Sendable, Hashable, CaseIterable {
    case dimension
    case explicitValues = "explicit_values"
}

/// Planned variable mode switch disclosing populated values or defaults that would be discarded.
public struct DashboardVariableModeSwitchPlan: Sendable, Hashable {
    public let variableID: UUID
    public let variableName: String
    public let targetMode: DashboardVariableMode
    public let fieldsToClear: [String]

    public var requiresConfirmation: Bool { !fieldsToClear.isEmpty }

    public init(
        variableID: UUID,
        variableName: String,
        targetMode: DashboardVariableMode,
        fieldsToClear: [String]
    ) {
        self.variableID = variableID
        self.variableName = variableName
        self.targetMode = targetMode
        self.fieldsToClear = fieldsToClear
    }
}

/// Fail-closed errors raised when a safe inspector refactor cannot proceed.
public enum DashboardInspectorRefactorError: Error, Sendable, Hashable, LocalizedError {
    case invalidName(String)
    case unparsableFormulas([DashboardUnparsableFormulaLocation])

    public var errorDescription: String? {
        switch self {
        case .invalidName(let message):
            return message
        case .unparsableFormulas(let locations):
            let summary = locations.map { "\($0.displayTitle): \($0.message)" }.joined(separator: "; ")
            return "Fix unparsable formulas before renaming: \(summary)"
        }
    }
}

/// Pure AST-token-aware formula identifier rewriter backed by `#238` `DashboardFormulaParser`.
public enum DashboardFormulaTokenRewriter: Sendable {
    /// Parses `expression` with `#238` and replaces ONLY exact identifier tokens equal to `oldName`
    /// with `newName`, preserving surrounding whitespace, operators, and formatting verbatim.
    public static func renameIdentifier(
        in expression: String,
        from oldName: String,
        to newName: String
    ) throws -> String {
        let parsed = try DashboardFormulaParser.parse(expression)
        guard oldName != newName else {
            return expression
        }
        let matchingSpans = parsed.identifierOccurrences
            .filter { $0.name == oldName }
            .map(\.span)
            .sorted { $0.runeOffset > $1.runeOffset }
        guard !matchingSpans.isEmpty else {
            return expression
        }

        var updated = expression
        for span in matchingSpans {
            guard let range = span.stringRange(in: updated) else {
                continue
            }
            updated.replaceSubrange(range, with: newName)
        }
        return updated
    }
}

// MARK: - DashboardEditSession Variable & Query Safe Refactors

extension DashboardEditSession {
    /// Computes the derived single-source reference index for the current draft.
    public func makeReferenceIndex() -> DashboardInspectorReferenceIndex {
        DashboardInspectorReferenceIndex(draft: draft)
    }

    public func variableRefactorImpact(id: UUID) -> DashboardRefactorImpact? {
        guard let variable = variable(id: id) else { return nil }
        let index = makeReferenceIndex()
        return DashboardRefactorImpact(
            entityName: variable.name,
            references: index.references(toVariable: variable.name),
            unknownObjectWarnings: index.unknownObjectWarnings
        )
    }

    /// Atomically renames a variable and rewrites exact `$oldName` tokens across known interpolatable
    /// board, named-query, and widget fields while leaving `$$` escapes and unknown fields untouched.
    public func renameVariableSafely(id: UUID, to newName: String) throws {
        guard let variableIndex = draft.variables.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(entity: .variable(id: id, name: nil, field: "name"))
        }
        let oldName = draft.variables[variableIndex].name
        guard newName != oldName else { return }
        if let diagnostic = DashboardInspectorValidation.validateVariableName(
            newName,
            excludingID: id,
            in: draft
        ) {
            throw DashboardInspectorRefactorError.invalidName(diagnostic.message)
        }

        var candidate = draft
        candidate.variables[variableIndex].name = newName
        candidate.variables[variableIndex].rawObject["name"] = .string(newName)
        candidate.hasMutatedVariables = true

        Self.rewriteVariableTokens(in: &candidate, oldName: oldName, newName: newName)
        try commitCandidate(candidate, preferredSelection: .variable(id))
    }

    public func planVariableModeSwitch(
        id: UUID,
        to targetMode: DashboardVariableMode
    ) -> DashboardVariableModeSwitchPlan? {
        guard let variable = variable(id: id) else { return nil }
        var fieldsToClear: [String] = []
        switch targetMode {
        case .dimension:
            if !variable.values.isEmpty { fieldsToClear.append("values") }
        case .explicitValues:
            if variable.from != nil { fieldsToClear.append("from") }
            if let defaultValue = variable.defaultValue, !variable.values.contains(defaultValue) {
                fieldsToClear.append("default")
            }
        }
        return DashboardVariableModeSwitchPlan(
            variableID: id,
            variableName: variable.name,
            targetMode: targetMode,
            fieldsToClear: fieldsToClear
        )
    }

    public func applyVariableModeSwitch(
        id: UUID,
        to targetMode: DashboardVariableMode,
        starterExplicitValues: [String] = []
    ) throws {
        try updateVariable(id: id) { mutation in
            switch targetMode {
            case .dimension:
                mutation.setValues([])
                mutation.setFrom(.dimension)
            case .explicitValues:
                mutation.setFrom(nil)
                let nextValues = mutation.values.isEmpty ? starterExplicitValues : mutation.values
                mutation.setValues(nextValues)
                if let currentDefault = mutation.defaultValue, !nextValues.contains(currentDefault) {
                    mutation.setDefaultValue(nil)
                }
            }
        }
    }

    public func removeVariableWithDeterministicSelection(id: UUID) throws {
        guard let index = draft.variables.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(entity: .variable(id: id, name: nil, field: nil))
        }
        let nextSelection: DashboardEditSelection = {
            guard selection == .variable(id) else { return selection }
            if index + 1 < draft.variables.count {
                return .variable(draft.variables[index + 1].id)
            }
            if index > 0 {
                return .variable(draft.variables[index - 1].id)
            }
            return .board
        }()

        var candidate = draft
        candidate.variables.remove(at: index)
        candidate.hasMutatedVariables = true
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }
}
