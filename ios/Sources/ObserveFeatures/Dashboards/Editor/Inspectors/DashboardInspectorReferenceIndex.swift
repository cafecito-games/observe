// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Exact location of a variable, named-query, or named-formula reference within a draft document.
public struct DashboardReferenceOccurrence: Sendable, Hashable, Identifiable {
    public let id: String
    public let entity: DashboardEditEntityRef
    public let displayTitle: String
    public let field: String

    public init(entity: DashboardEditEntityRef, displayTitle: String, field: String) {
        self.entity = entity
        self.displayTitle = displayTitle
        self.field = field
        self.id = "\(entity.description)::\(field)"
    }
}

/// Identifies a formula expression in the draft that failed to parse with `#238`.
public struct DashboardUnparsableFormulaLocation: Sendable, Hashable, Identifiable {
    public let id: String
    public let entity: DashboardEditEntityRef
    public let displayTitle: String
    public let message: String

    public init(entity: DashboardEditEntityRef, displayTitle: String, message: String) {
        self.entity = entity
        self.displayTitle = displayTitle
        self.message = message
        self.id = "\(entity.description)::\(message)"
    }
}

/// Disclosure warning for an opaque unknown field or unsupported widget whose contents cannot be
/// inspected or rewritten during safe refactors.
public struct DashboardUnknownObjectWarning: Sendable, Hashable, Identifiable {
    public let id: String
    public let entity: DashboardEditEntityRef
    public let description: String

    public init(entity: DashboardEditEntityRef, description: String) {
        self.entity = entity
        self.description = description
        self.id = "\(entity.description)::\(description)"
    }
}

/// Derived single-source reference index over a ``DashboardDocumentDraft``.
///
/// Shared by rename refactors, delete-impact disclosures, local diagnostics, and `#238` formula
/// completion so they never disagree. Derived strictly on demand and never persisted.
public struct DashboardInspectorReferenceIndex: Sendable, Hashable {
    public let formulaSymbols: DashboardFormulaSymbols
    public let boardFormulaReport: DashboardBoardFormulaReport
    public let variableReferencesByName: [String: [DashboardReferenceOccurrence]]
    public let queryReferencesByName: [String: [DashboardReferenceOccurrence]]
    public let formulaReferencesByName: [String: [DashboardReferenceOccurrence]]
    public let queryFormulaUsageNames: Set<String>
    public let unparsableFormulas: [DashboardUnparsableFormulaLocation]
    public let unknownObjectWarnings: [DashboardUnknownObjectWarning]

    /// Builds a deterministic reference index for `draft`.
    public init(draft: DashboardDocumentDraft) {
        let queryNameSet = Set(draft.queries.map(\.name))
        let formulaMap = Dictionary(
            draft.formulas.map { ($0.name, $0.expression) },
            uniquingKeysWith: { first, _ in first }
        )
        let symbols = DashboardFormulaSymbols(queries: queryNameSet, formulas: formulaMap)
        self.formulaSymbols = symbols
        self.boardFormulaReport = DashboardFormulaLinter.lintBoard(symbols: symbols)

        var accumulator = IndexAccumulator(
            queryNames: queryNameSet,
            formulaNames: Set(formulaMap.keys)
        )
        accumulator.indexBoard(draft)
        accumulator.indexNamedQueries(draft)
        accumulator.indexNamedFormulas(draft)
        accumulator.indexSectionsAndWidgets(draft)

        self.variableReferencesByName = accumulator.variableRefs
        self.queryReferencesByName = accumulator.queryRefs
        self.formulaReferencesByName = accumulator.formulaRefs
        self.queryFormulaUsageNames = accumulator.queryFormulaUsers
        self.unparsableFormulas = accumulator.unparsableFormulas
        self.unknownObjectWarnings = accumulator.unknownWarnings
    }

    public func references(toVariable name: String) -> [DashboardReferenceOccurrence] {
        variableReferencesByName[name] ?? []
    }

    public func references(toNamedQuery name: String) -> [DashboardReferenceOccurrence] {
        queryReferencesByName[name] ?? []
    }

    public func references(toNamedFormula name: String) -> [DashboardReferenceOccurrence] {
        formulaReferencesByName[name] ?? []
    }

    public func isQueryUsedInAnyFormula(_ name: String) -> Bool {
        queryFormulaUsageNames.contains(name)
    }

    /// Cycle-safe completion candidates for either a named formula or inline widget formula.
    public func formulaCompletions(
        editingFormulaName: String? = nil,
        prefix: String = ""
    ) -> [DashboardFormulaCompletionCandidate] {
        DashboardFormulaLinter.completionCandidates(
            symbols: formulaSymbols,
            editingFormulaName: editingFormulaName,
            prefix: prefix
        )
    }

    // MARK: - Exact `$name` Scanner & Rewriter

    /// Extracts distinct `$name` interpolation references in first-appearance order while treating
    /// `$$` as an escaped literal dollar sign, matching `sdk/go/dashboard/validate.go`.
    public static func extractVariableReferences(from input: String) -> [String] {
        guard input.contains("$") else { return [] }
        let bytes = Array(input.utf8)
        var seen: Set<String> = []
        var references: [String] = []
        var index = 0

        while index < bytes.count {
            guard bytes[index] == UInt8(ascii: "$") else {
                index += 1
                continue
            }
            if index + 1 < bytes.count, bytes[index + 1] == UInt8(ascii: "$") {
                index += 2
                continue
            }
            let start = index + 1
            guard start < bytes.count, isVariableStart(bytes[start]) else {
                index += 1
                continue
            }
            var end = start + 1
            while end < bytes.count, isVariableContinue(bytes[end]) {
                end += 1
            }
            if let name = String(bytes: bytes[start..<end], encoding: .utf8) {
                if seen.insert(name).inserted {
                    references.append(name)
                }
            }
            index = end
        }
        return references
    }

    /// Replaces exact `$oldName` tokens with `$newName` without altering `$$` escapes or longer
    /// identifiers such as `$oldName_suffix`.
    private struct ReplacementCursor {
        let oldName: String
        let newBytes: [UInt8]
        var output: [UInt8] = []
        var didChange: Bool = false
    }

    public static func replaceVariableReferences(
        in input: String,
        oldName: String,
        newName: String
    ) -> String {
        guard oldName != newName, input.contains("$") else {
            return input
        }
        let bytes = Array(input.utf8)
        var cursor = ReplacementCursor(oldName: oldName, newBytes: Array(newName.utf8))
        cursor.output.reserveCapacity(bytes.count)
        var index = 0

        while index < bytes.count {
            index = advanceReplacement(bytes: bytes, index: index, cursor: &cursor)
        }

        guard cursor.didChange else { return input }
        return String(bytes: cursor.output, encoding: .utf8) ?? input
    }

    private static func advanceReplacement(
        bytes: [UInt8],
        index: Int,
        cursor: inout ReplacementCursor
    ) -> Int {
        let current = bytes[index]
        guard current == UInt8(ascii: "$") else {
            cursor.output.append(current)
            return index + 1
        }
        if index + 1 < bytes.count, bytes[index + 1] == UInt8(ascii: "$") {
            cursor.output.append(UInt8(ascii: "$"))
            cursor.output.append(UInt8(ascii: "$"))
            return index + 2
        }
        let start = index + 1
        guard start < bytes.count, isVariableStart(bytes[start]) else {
            cursor.output.append(current)
            return index + 1
        }
        var end = start + 1
        while end < bytes.count, isVariableContinue(bytes[end]) {
            end += 1
        }
        let candidate = String(bytes: bytes[start..<end], encoding: .utf8)
        cursor.output.append(UInt8(ascii: "$"))
        if candidate == cursor.oldName {
            cursor.output.append(contentsOf: cursor.newBytes)
            cursor.didChange = true
        } else {
            cursor.output.append(contentsOf: bytes[start..<end])
        }
        return end
    }

    private static func isVariableStart(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "Z"))
            || byte == UInt8(ascii: "_")
    }

    private static func isVariableContinue(_ byte: UInt8) -> Bool {
        isVariableStart(byte) || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }
}
