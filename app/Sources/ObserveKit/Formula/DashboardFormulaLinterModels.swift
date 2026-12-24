// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Declared query and named-formula symbol table for board-aware formula linting and completion.
public struct DashboardFormulaSymbols: Sendable, Hashable {
    public let queries: Set<String>
    public let formulas: [String: String]

    public init(queries: Set<String> = [], formulas: [String: String] = [:]) {
        self.queries = queries
        self.formulas = formulas
    }

    public init(document: DashboardDocument) {
        self.queries = Set(document.queries.keys)
        self.formulas = document.formulas
    }
}

/// Classification of an unresolved or reserved identifier referenced by a formula expression.
public enum DashboardFormulaReferenceIssueKind: String, Sendable, Hashable, Codable {
    case reserved
    case unknown
}

/// One unresolved or reserved identifier reference discovered in a formula expression.
public struct DashboardFormulaReferenceIssue: Sendable, Hashable {
    public let formula: String?
    public let name: String
    public let kind: DashboardFormulaReferenceIssueKind
    public let span: DashboardFormulaSpan?

    public init(
        formula: String? = nil,
        name: String,
        kind: DashboardFormulaReferenceIssueKind,
        span: DashboardFormulaSpan? = nil
    ) {
        self.formula = formula
        self.name = name
        self.kind = kind
        self.span = span
    }
}

/// Partition of distinct identifiers in a formula into declared leaves, declared formulas, and issues.
public struct DashboardFormulaClassifiedReferences: Sendable, Hashable {
    public let leaves: [String]
    public let formulas: [String]
    public let issues: [DashboardFormulaReferenceIssue]

    public init(
        leaves: [String],
        formulas: [String],
        issues: [DashboardFormulaReferenceIssue]
    ) {
        self.leaves = leaves
        self.formulas = formulas
        self.issues = issues
    }
}

/// Resolved dependency graph across a board's declared named formulas matching Go's `formula.ReferenceGraph`.
public struct DashboardFormulaReferenceGraph: Sendable, Hashable {
    public let order: [String]
    public let cycles: [[String]]
    public let cyclicFormulas: Set<String>
    public let directLeaves: [String: [String]]
    public let directFormulas: [String: [String]]
    public let resolvedLeaves: [String: [String]]
    public let issues: [String: [DashboardFormulaReferenceIssue]]

    public init(
        order: [String] = [],
        cycles: [[String]] = [],
        cyclicFormulas: Set<String> = [],
        directLeaves: [String: [String]] = [:],
        directFormulas: [String: [String]] = [:],
        resolvedLeaves: [String: [String]] = [:],
        issues: [String: [DashboardFormulaReferenceIssue]] = [:]
    ) {
        self.order = order
        self.cycles = cycles
        self.cyclicFormulas = cyclicFormulas
        self.directLeaves = directLeaves
        self.directFormulas = directFormulas
        self.resolvedLeaves = resolvedLeaves
        self.issues = issues
    }
}

/// Symbol category for an autocomplete candidate in a formula editor.
public enum DashboardFormulaSymbolKind: String, Sendable, Hashable, Codable {
    case query
    case formula
}

/// One legal completion candidate offered while authoring a dashboard formula.
public struct DashboardFormulaCompletionCandidate: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(kind.rawValue):\(name)"
    }

    public let name: String
    public let kind: DashboardFormulaSymbolKind

    public init(name: String, kind: DashboardFormulaSymbolKind) {
        self.name = name
        self.kind = kind
    }
}

/// Pure client-side analysis result for a single dashboard formula expression.
///
/// ``isLocallyClean`` indicates only that no formula-specific issue is known to this client.
/// Server `dry_run` remains the publication authority.
public struct DashboardFormulaAnalysis: Sendable, Hashable {
    public let sourceText: String
    public let parsedExpression: DashboardFormulaExpression?
    public let foldedExpression: DashboardFormulaExpression?
    public let referencedIdentifiers: [String]
    public let directQueryReferences: [String]
    public let directFormulaReferences: [String]
    public let resolvedLeafQueries: [String]
    public let diagnostics: [DashboardFormulaDiagnostic]

    /// `true` when no local formula-specific diagnostic was found. Does not guarantee server acceptance.
    public var isLocallyClean: Bool {
        diagnostics.isEmpty
    }

    public init(
        sourceText: String,
        parsedExpression: DashboardFormulaExpression? = nil,
        foldedExpression: DashboardFormulaExpression? = nil,
        referencedIdentifiers: [String] = [],
        directQueryReferences: [String] = [],
        directFormulaReferences: [String] = [],
        resolvedLeafQueries: [String] = [],
        diagnostics: [DashboardFormulaDiagnostic] = []
    ) {
        self.sourceText = sourceText
        self.parsedExpression = parsedExpression
        self.foldedExpression = foldedExpression
        self.referencedIdentifiers = referencedIdentifiers
        self.directQueryReferences = directQueryReferences
        self.directFormulaReferences = directFormulaReferences
        self.resolvedLeafQueries = resolvedLeafQueries
        self.diagnostics = diagnostics
    }
}

/// Board-wide local formula diagnostic report across declared queries and named formulas.
public struct DashboardBoardFormulaReport: Sendable, Hashable {
    public let queryDiagnostics: [String: [DashboardFormulaDiagnostic]]
    public let formulaAnalyses: [String: DashboardFormulaAnalysis]
    public let graph: DashboardFormulaReferenceGraph
    public let allDiagnostics: [DashboardFormulaDiagnostic]

    /// `true` when no local formula-specific diagnostic was found across the board.
    public var isLocallyClean: Bool {
        allDiagnostics.isEmpty
    }

    public init(
        queryDiagnostics: [String: [DashboardFormulaDiagnostic]],
        formulaAnalyses: [String: DashboardFormulaAnalysis],
        graph: DashboardFormulaReferenceGraph,
        allDiagnostics: [DashboardFormulaDiagnostic]
    ) {
        self.queryDiagnostics = queryDiagnostics
        self.formulaAnalyses = formulaAnalyses
        self.graph = graph
        self.allDiagnostics = allDiagnostics
    }
}
