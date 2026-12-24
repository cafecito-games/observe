// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardFormulaLinter {
    internal static func lintParsedExpression(_ context: ExpressionLintContext) -> DashboardFormulaAnalysis {
        let validLeaves = Set(context.symbols.queries.filter { !DashboardFormulaReservedNames.isReserved($0) })
        let (effectiveFormulas, unparseable) = buildEffectiveFormulas(
            symbols: context.symbols,
            editingFormulaName: context.editingFormulaName,
            draftExpression: context.parsed
        )
        let formulaNames = Set(effectiveFormulas.keys)
        let graph = resolveGraph(expressions: effectiveFormulas, leaves: validLeaves)
        let classified = classifyReferences(
            formulaName: context.editingFormulaName,
            expression: context.parsed,
            leaves: validLeaves,
            formulas: formulaNames
        )
        let refDiags = collectIdentifierDiagnostics(
            occurrences: context.parsed.identifierOccurrences,
            allQueries: context.symbols.queries,
            validLeaves: validLeaves,
            formulaNames: formulaNames
        )
        let cycleDiags = collectCycleDiagnostics(
            occurrences: context.parsed.identifierOccurrences,
            editingFormulaName: context.editingFormulaName,
            graph: graph
        )
        let (resolvedLeaves, brokenRef) = expandExpressionLeaves(
            references: context.parsed.referencedIdentifiers,
            validLeaves: validLeaves,
            formulaNames: formulaNames,
            unparseableFormulas: unparseable,
            graph: graph
        )

        var diagnostics = context.initialDiagnostics + refDiags + cycleDiags
        if let noLeaf = noDeclaredQueryDiagnostic(
            referencedCount: context.parsed.referencedIdentifiers.count,
            resolvedLeaves: resolvedLeaves,
            hasBlocker: !refDiags.isEmpty || !cycleDiags.isEmpty || brokenRef
        ) {
            diagnostics.append(noLeaf)
        }
        return DashboardFormulaAnalysis(
            sourceText: context.sourceText,
            parsedExpression: context.parsed,
            foldedExpression: context.folded,
            referencedIdentifiers: context.parsed.referencedIdentifiers,
            directQueryReferences: classified.leaves,
            directFormulaReferences: classified.formulas,
            resolvedLeafQueries: resolvedLeaves,
            diagnostics: diagnostics
        )
    }

    internal static func lintDeclaredQueries(
        _ queries: Set<String>,
        formulaNames: Set<String>
    ) -> ([String: [DashboardFormulaDiagnostic]], [DashboardFormulaDiagnostic]) {
        var byQuery: [String: [DashboardFormulaDiagnostic]] = [:]
        var flat: [DashboardFormulaDiagnostic] = []

        for queryName in queries.sorted() {
            var issues: [DashboardFormulaDiagnostic] = []
            if DashboardFormulaReservedNames.isReserved(queryName) {
                issues.append(
                    DashboardFormulaDiagnostic(
                        kind: .reservedName,
                        message:
                            "\"\(queryName)\" is reserved for a future formula function "
                            + "and cannot be used as a query name",
                        identifier: queryName
                    )
                )
            }
            if formulaNames.contains(queryName) {
                issues.append(
                    DashboardFormulaDiagnostic(
                        kind: .nameCollision,
                        message: "\"\(queryName)\" is declared as both a query and a formula",
                        identifier: queryName
                    )
                )
            }
            if !issues.isEmpty {
                byQuery[queryName] = issues
                flat.append(contentsOf: issues)
            }
        }
        return (byQuery, flat)
    }

    internal static func parseBoardFormulas(symbols: DashboardFormulaSymbols) -> BoardFormulaParseResult {
        var result = BoardFormulaParseResult()
        for formulaName in symbols.formulas.keys.sorted() {
            result.graphExpressions.updateValue(nil, forKey: formulaName)
            let nameIssues = validateDeclaredFormulaName(formulaName, queries: symbols.queries)
            if !nameIssues.isEmpty {
                result.baseDiagnostics[formulaName] = nameIssues
                continue
            }
            let rawText = symbols.formulas[formulaName] ?? ""
            do {
                let parsed = try DashboardFormulaParser.parse(rawText)
                result.parsed[formulaName] = parsed
                result.folded[formulaName] = try DashboardFormulaFolder.fold(parsed)
                result.graphExpressions[formulaName] = parsed
                result.usableSyntax.insert(formulaName)
            } catch {
                result.baseDiagnostics[formulaName] = [asFormulaDiagnostic(error)]
            }
        }
        return result
    }

    internal static func buildBoardFormulaAnalysis(
        formulaName: String,
        symbols: DashboardFormulaSymbols,
        validLeaves: Set<String>,
        parseResult: BoardFormulaParseResult,
        graph: DashboardFormulaReferenceGraph
    ) -> DashboardFormulaAnalysis {
        let rawText = symbols.formulas[formulaName] ?? ""
        let parsed = parseResult.parsed[formulaName]
        let folded = parseResult.folded[formulaName]
        var diagnostics = parseResult.baseDiagnostics[formulaName] ?? []

        guard let parsed, parseResult.usableSyntax.contains(formulaName) else {
            return DashboardFormulaAnalysis(
                sourceText: rawText,
                parsedExpression: parsed,
                foldedExpression: folded,
                referencedIdentifiers: parsed?.referencedIdentifiers ?? [],
                diagnostics: diagnostics
            )
        }

        let formulaNames = Set(symbols.formulas.keys)
        let referenceDiagnostics = collectIdentifierDiagnostics(
            occurrences: parsed.identifierOccurrences,
            allQueries: symbols.queries,
            validLeaves: validLeaves,
            formulaNames: formulaNames
        )
        diagnostics.append(contentsOf: referenceDiagnostics)

        let cycleDiagnostics = collectCycleDiagnostics(
            occurrences: parsed.identifierOccurrences,
            editingFormulaName: formulaName,
            graph: graph
        )
        diagnostics.append(contentsOf: cycleDiagnostics)

        let resolved = graph.resolvedLeaves[formulaName] ?? []
        let referencesInvalid = (graph.directFormulas[formulaName] ?? []).contains {
            !parseResult.usableSyntax.contains($0) || !(graph.issues[$0]?.isEmpty ?? true)
        }
        if referenceDiagnostics.isEmpty && cycleDiagnostics.isEmpty && !referencesInvalid && resolved.isEmpty {
            diagnostics.append(
                DashboardFormulaDiagnostic(
                    kind: .noDeclaredQuery,
                    message: "formula must reference at least one declared query",
                    identifier: formulaName
                )
            )
        }

        return DashboardFormulaAnalysis(
            sourceText: rawText,
            parsedExpression: parsed,
            foldedExpression: folded,
            referencedIdentifiers: parsed.referencedIdentifiers,
            directQueryReferences: graph.directLeaves[formulaName] ?? [],
            directFormulaReferences: graph.directFormulas[formulaName] ?? [],
            resolvedLeafQueries: resolved,
            diagnostics: diagnostics
        )
    }

    internal static func validateDeclaredFormulaName(
        _ name: String,
        queries: Set<String>
    ) -> [DashboardFormulaDiagnostic] {
        var issues: [DashboardFormulaDiagnostic] = []
        if !DashboardFormulaReservedNames.isValidIdentifier(name) {
            issues.append(
                DashboardFormulaDiagnostic(
                    kind: .invalidFormulaName,
                    message: "invalid formula name \"\(name)\" (must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$)",
                    identifier: name
                )
            )
        } else if DashboardFormulaReservedNames.isReserved(name) {
            issues.append(
                DashboardFormulaDiagnostic(
                    kind: .reservedName,
                    message:
                        "\"\(name)\" is reserved for a future formula function "
                        + "and cannot be used as a formula name",
                    identifier: name
                )
            )
        }
        if queries.contains(name) {
            issues.append(
                DashboardFormulaDiagnostic(
                    kind: .nameCollision,
                    message: "\"\(name)\" is already declared as a query; a name may be a query or a formula, not both",
                    identifier: name
                )
            )
        }
        return issues
    }

    internal static func asFormulaDiagnostic(_ error: any Error) -> DashboardFormulaDiagnostic {
        if let diagnostic = error as? DashboardFormulaDiagnostic {
            return diagnostic
        }
        return DashboardFormulaDiagnostic(kind: .unexpectedToken, message: error.localizedDescription)
    }
}

extension DashboardFormulaLinter {
    private static func buildEffectiveFormulas(
        symbols: DashboardFormulaSymbols,
        editingFormulaName: String?,
        draftExpression: DashboardFormulaExpression
    ) -> ([String: DashboardFormulaExpression?], Set<String>) {
        var effective: [String: DashboardFormulaExpression?] = [:]
        var unparseable: Set<String> = []
        for (name, raw) in symbols.formulas {
            if let editingName = editingFormulaName, name == editingName {
                continue
            }
            if let parsed = parseAndFoldOrNil(raw) {
                effective[name] = parsed
            } else {
                effective.updateValue(nil, forKey: name)
                unparseable.insert(name)
            }
        }
        if let editingName = editingFormulaName {
            effective[editingName] = draftExpression
        }
        return (effective, unparseable)
    }

    private static func parseAndFoldOrNil(_ raw: String) -> DashboardFormulaExpression? {
        guard let parsed = try? DashboardFormulaParser.parse(raw),
            (try? DashboardFormulaFolder.fold(parsed)) != nil
        else {
            return nil
        }
        return parsed
    }

    private static func collectIdentifierDiagnostics(
        occurrences: [DashboardFormulaIdentifierReference],
        allQueries: Set<String>,
        validLeaves: Set<String>,
        formulaNames: Set<String>
    ) -> [DashboardFormulaDiagnostic] {
        var diagnostics: [DashboardFormulaDiagnostic] = []
        for occurrence in occurrences {
            if DashboardFormulaReservedNames.isReserved(occurrence.name) {
                diagnostics.append(
                    DashboardFormulaDiagnostic(
                        kind: .reservedName,
                        message:
                            "\"\(occurrence.name)\" is reserved for a future formula function "
                            + "and cannot be used as a name",
                        span: occurrence.span,
                        identifier: occurrence.name
                    )
                )
            } else if allQueries.contains(occurrence.name) && formulaNames.contains(occurrence.name) {
                diagnostics.append(
                    DashboardFormulaDiagnostic(
                        kind: .nameCollision,
                        message: "\"\(occurrence.name)\" is declared as both a query and a formula",
                        span: occurrence.span,
                        identifier: occurrence.name
                    )
                )
            } else if !validLeaves.contains(occurrence.name) && !formulaNames.contains(occurrence.name) {
                diagnostics.append(
                    DashboardFormulaDiagnostic(
                        kind: .undeclaredReference,
                        message: "references undeclared query or formula \"\(occurrence.name)\"",
                        span: occurrence.span,
                        identifier: occurrence.name
                    )
                )
            }
        }
        return diagnostics
    }

    private static func collectCycleDiagnostics(
        occurrences: [DashboardFormulaIdentifierReference],
        editingFormulaName: String?,
        graph: DashboardFormulaReferenceGraph
    ) -> [DashboardFormulaDiagnostic] {
        if let editingName = editingFormulaName {
            guard graph.cyclicFormulas.contains(editingName) else {
                return []
            }
            let path = cyclePath(for: editingName, in: graph)
            let span = occurrences.first(where: { graph.cyclicFormulas.contains($0.name) })?.span
            return [
                DashboardFormulaDiagnostic(
                    kind: .referenceCycle,
                    message: "formula reference cycle: \(path.joined(separator: " -> "))",
                    span: span,
                    identifier: editingName,
                    cyclePath: path
                )
            ]
        }

        var diagnostics: [DashboardFormulaDiagnostic] = []
        var reported: Set<String> = []
        for occurrence in occurrences where graph.cyclicFormulas.contains(occurrence.name) {
            guard reported.insert(occurrence.name).inserted else {
                continue
            }
            let path = cyclePath(for: occurrence.name, in: graph)
            diagnostics.append(
                DashboardFormulaDiagnostic(
                    kind: .referenceCycle,
                    message: "formula reference cycle: \(path.joined(separator: " -> "))",
                    span: occurrence.span,
                    identifier: occurrence.name,
                    cyclePath: path
                )
            )
        }
        return diagnostics
    }

    private static func expandExpressionLeaves(
        references: [String],
        validLeaves: Set<String>,
        formulaNames: Set<String>,
        unparseableFormulas: Set<String>,
        graph: DashboardFormulaReferenceGraph
    ) -> ([String], Bool) {
        var expanded: [String] = []
        var referencesBrokenFormula = false
        for reference in references {
            if validLeaves.contains(reference) {
                expanded.append(reference)
            } else if formulaNames.contains(reference) {
                if unparseableFormulas.contains(reference) || !(graph.issues[reference]?.isEmpty ?? true) {
                    referencesBrokenFormula = true
                }
                expanded.append(contentsOf: graph.resolvedLeaves[reference] ?? [])
            }
        }
        return (dedupeInOrder(expanded), referencesBrokenFormula)
    }

    private static func noDeclaredQueryDiagnostic(
        referencedCount: Int,
        resolvedLeaves: [String],
        hasBlocker: Bool
    ) -> DashboardFormulaDiagnostic? {
        if referencedCount == 0 {
            return DashboardFormulaDiagnostic(
                kind: .noDeclaredQuery,
                message: "formula must reference at least one declared query"
            )
        }
        if !hasBlocker && resolvedLeaves.isEmpty {
            return DashboardFormulaDiagnostic(
                kind: .noDeclaredQuery,
                message: "formula must resolve to at least one declared query"
            )
        }
        return nil
    }
}
