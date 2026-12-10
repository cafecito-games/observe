// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Pure, board-aware formula linter and cycle-safe completion source matching
/// `sdk/go/dashboard/formula/graph.go` and `sdk/go/dashboard/validate_formula.go`.
public enum DashboardFormulaLinter: Sendable {
    internal struct ExpressionLintContext {
        let sourceText: String
        let parsed: DashboardFormulaExpression
        let folded: DashboardFormulaExpression
        let symbols: DashboardFormulaSymbols
        let editingFormulaName: String?
        let initialDiagnostics: [DashboardFormulaDiagnostic]
    }

    internal struct BoardFormulaParseResult {
        var graphExpressions: [String: DashboardFormulaExpression?] = [:]
        var parsed: [String: DashboardFormulaExpression] = [:]
        var folded: [String: DashboardFormulaExpression] = [:]
        var baseDiagnostics: [String: [DashboardFormulaDiagnostic]] = [:]
        var usableSyntax: Set<String> = []
    }

    /// Analyzes a single formula expression (inline widget formula or named formula draft) against
    /// `symbols` without performing any telemetry evaluation or network request.
    public static func analyze(
        _ expressionText: String,
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String? = nil
    ) -> DashboardFormulaAnalysis {
        var diagnostics: [DashboardFormulaDiagnostic] = []
        if let editingName = editingFormulaName {
            diagnostics.append(contentsOf: validateDeclaredFormulaName(editingName, queries: symbols.queries))
        }

        let parsed: DashboardFormulaExpression
        do {
            parsed = try DashboardFormulaParser.parse(expressionText)
        } catch {
            diagnostics.append(asFormulaDiagnostic(error))
            return DashboardFormulaAnalysis(sourceText: expressionText, diagnostics: diagnostics)
        }

        let folded: DashboardFormulaExpression
        do {
            folded = try DashboardFormulaFolder.fold(parsed)
        } catch {
            diagnostics.append(asFormulaDiagnostic(error))
            return DashboardFormulaAnalysis(
                sourceText: expressionText,
                parsedExpression: parsed,
                referencedIdentifiers: parsed.referencedIdentifiers,
                diagnostics: diagnostics
            )
        }

        return lintParsedExpression(
            ExpressionLintContext(
                sourceText: expressionText,
                parsed: parsed,
                folded: folded,
                symbols: symbols,
                editingFormulaName: editingFormulaName,
                initialDiagnostics: diagnostics
            )
        )
    }

    /// Lints every declared query name and named formula on a board deterministically.
    public static func lintBoard(symbols: DashboardFormulaSymbols) -> DashboardBoardFormulaReport {
        let formulaNameSet = Set(symbols.formulas.keys)
        let (queryDiagnostics, queryDiagnosticList) = lintDeclaredQueries(
            symbols.queries,
            formulaNames: formulaNameSet
        )
        let validLeaves = Set(symbols.queries.filter { !DashboardFormulaReservedNames.isReserved($0) })
        let parseResult = parseBoardFormulas(symbols: symbols)
        let graph = resolveGraph(expressions: parseResult.graphExpressions, leaves: validLeaves)

        var formulaAnalyses: [String: DashboardFormulaAnalysis] = [:]
        var allDiagnostics = queryDiagnosticList
        for formulaName in symbols.formulas.keys.sorted() {
            let analysis = buildBoardFormulaAnalysis(
                formulaName: formulaName,
                symbols: symbols,
                validLeaves: validLeaves,
                parseResult: parseResult,
                graph: graph
            )
            formulaAnalyses[formulaName] = analysis
            allDiagnostics.append(contentsOf: analysis.diagnostics)
        }

        return DashboardBoardFormulaReport(
            queryDiagnostics: queryDiagnostics,
            formulaAnalyses: formulaAnalyses,
            graph: graph,
            allDiagnostics: allDiagnostics
        )
    }

    /// Convenience wrapper linting all queries and named formulas declared on `document`.
    public static func lintBoard(_ document: DashboardDocument) -> DashboardBoardFormulaReport {
        lintBoard(symbols: DashboardFormulaSymbols(document: document))
    }

    /// Returns legal query and formula identifiers for autocompletion in the current editing context,
    /// excluding reserved names, colliding names, `editingFormulaName`, already-cyclic formulas,
    /// and any named formula that would create a direct or indirect reference cycle.
    public static func completionCandidates(
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String? = nil,
        prefix: String = ""
    ) -> [DashboardFormulaCompletionCandidate] {
        let validQueries = symbols.queries.filter {
            DashboardFormulaReservedNames.isValidIdentifier($0) && !DashboardFormulaReservedNames.isReserved($0)
        }
        let graph = buildCompletionGraph(
            formulas: symbols.formulas,
            validQueries: validQueries,
            editingFormulaName: editingFormulaName
        )

        var candidates = validQueries.sorted().map {
            DashboardFormulaCompletionCandidate(name: $0, kind: .query)
        }
        for formulaName in symbols.formulas.keys.sorted() {
            guard
                isLegalFormulaCandidate(
                    formulaName,
                    symbols: symbols,
                    editingFormulaName: editingFormulaName,
                    graph: graph
                )
            else {
                continue
            }
            candidates.append(DashboardFormulaCompletionCandidate(name: formulaName, kind: .formula))
        }

        return filterAndSortCandidates(candidates, prefix: prefix)
    }

    private static func buildCompletionGraph(
        formulas: [String: String],
        validQueries: Set<String>,
        editingFormulaName: String?
    ) -> DashboardFormulaReferenceGraph {
        var parsedExpressions: [String: DashboardFormulaExpression?] = [:]
        for (name, raw) in formulas {
            parsedExpressions.updateValue(try? DashboardFormulaParser.parse(raw), forKey: name)
        }
        if let editingName = editingFormulaName, parsedExpressions.index(forKey: editingName) == nil {
            parsedExpressions.updateValue(nil, forKey: editingName)
        }
        return resolveGraph(expressions: parsedExpressions, leaves: validQueries)
    }

    private static func isLegalFormulaCandidate(
        _ formulaName: String,
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String?,
        graph: DashboardFormulaReferenceGraph
    ) -> Bool {
        guard DashboardFormulaReservedNames.isValidIdentifier(formulaName),
            !DashboardFormulaReservedNames.isReserved(formulaName),
            !symbols.queries.contains(formulaName),
            !graph.cyclicFormulas.contains(formulaName)
        else {
            return false
        }
        if let editingName = editingFormulaName {
            if formulaName == editingName {
                return false
            }
            if reaches(start: formulaName, target: editingName, edges: graph.directFormulas) {
                return false
            }
        }
        return true
    }

    private static func filterAndSortCandidates(
        _ candidates: [DashboardFormulaCompletionCandidate],
        prefix: String
    ) -> [DashboardFormulaCompletionCandidate] {
        let trimmedPrefix = prefix.trimmingCharacters(in: .whitespacesAndNewlines)
        let filtered: [DashboardFormulaCompletionCandidate]
        if trimmedPrefix.isEmpty {
            filtered = candidates
        } else {
            let loweredPrefix = trimmedPrefix.lowercased()
            filtered = candidates.filter { $0.name.lowercased().hasPrefix(loweredPrefix) }
        }
        return filtered.sorted { lhs, rhs in
            if !trimmedPrefix.isEmpty {
                let lhsExact = lhs.name.hasPrefix(trimmedPrefix)
                let rhsExact = rhs.name.hasPrefix(trimmedPrefix)
                if lhsExact != rhsExact {
                    return lhsExact
                }
            }
            if lhs.name != rhs.name {
                return lhs.name < rhs.name
            }
            return lhs.kind.rawValue < rhs.kind.rawValue
        }
    }
}
