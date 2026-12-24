// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Formula Linter and Completions")
struct DashboardFormulaLinterTests {
    @Test("Highlights undeclared and case-insensitive reserved references while preserving parsed AST")
    func highlightsUndeclaredAndReservedReferencesWithExactSpans() {
        let symbols = DashboardFormulaSymbols(
            queries: ["errors", "total"],
            formulas: ["error_rate": "errors / total"]
        )

        let expression = "errors + missing_a + Min + missing_b"
        let analysis = DashboardFormulaLinter.analyze(expression, symbols: symbols)

        #expect(!analysis.isLocallyClean)
        #expect(analysis.parsedExpression != nil)
        #expect(analysis.referencedIdentifiers == ["errors", "missing_a", "Min", "missing_b"])
        #expect(analysis.directQueryReferences == ["errors"])

        #expect(analysis.diagnostics.count == 3)
        #expect(analysis.diagnostics[0].kind == .undeclaredReference)
        #expect(analysis.diagnostics[0].identifier == "missing_a")
        #expect(analysis.diagnostics[0].span == DashboardFormulaSpan(runeOffset: 9, runeLength: 9))
        #expect(analysis.diagnostics[0].source == .local)

        #expect(analysis.diagnostics[1].kind == .reservedName)
        #expect(analysis.diagnostics[1].identifier == "Min")
        #expect(analysis.diagnostics[1].span == DashboardFormulaSpan(runeOffset: 21, runeLength: 3))

        #expect(analysis.diagnostics[2].kind == .undeclaredReference)
        #expect(analysis.diagnostics[2].identifier == "missing_b")
        #expect(analysis.diagnostics[2].span == DashboardFormulaSpan(runeOffset: 27, runeLength: 9))
    }

    @Test("Reports query and formula namespace collisions and reserved declarations across board")
    func reportsNamespaceCollisionsAndReservedDeclarations() {
        let symbols = DashboardFormulaSymbols(
            queries: ["errors", "shared", "Rate"],
            formulas: [
                "shared": "errors * 100",
                "Avg": "errors + 1",
                "bad-name": "errors + 1",
                "caller": "shared + 1",
            ]
        )

        let report = DashboardFormulaLinter.lintBoard(symbols: symbols)
        #expect(!report.isLocallyClean)
        #expect(report.queryDiagnostics["Rate"]?.map(\.kind) == [.reservedName])
        #expect(report.queryDiagnostics["shared"]?.map(\.kind) == [.nameCollision])
        #expect(report.formulaAnalyses["shared"]?.diagnostics.map(\.kind) == [.nameCollision])
        #expect(report.formulaAnalyses["Avg"]?.diagnostics.map(\.kind) == [.reservedName])
        #expect(report.formulaAnalyses["bad-name"]?.diagnostics.map(\.kind) == [.invalidFormulaName])
        #expect(report.formulaAnalyses["caller"]?.diagnostics.map(\.kind) == [.nameCollision])
    }

    @Test("Deterministically reports every formula involved in or depending on a reference cycle")
    func reportsEveryFormulaInCycleDeterministically() {
        let symbols = DashboardFormulaSymbols(
            queries: ["errors"],
            formulas: [
                "entry": "beta + 1",
                "beta": "gamma + 1",
                "gamma": "beta + 1",
                "self_loop": "self_loop + 1",
                "clean": "errors * 100",
            ]
        )

        let firstReport = DashboardFormulaLinter.lintBoard(symbols: symbols)
        let secondReport = DashboardFormulaLinter.lintBoard(symbols: symbols)
        #expect(firstReport == secondReport)

        #expect(firstReport.graph.cycles == [["beta", "gamma", "beta"], ["self_loop", "self_loop"]])
        for cyclicName in ["beta", "entry", "gamma", "self_loop"] {
            let diagnostics = firstReport.formulaAnalyses[cyclicName]?.diagnostics ?? []
            #expect(diagnostics.contains(where: { $0.kind == .referenceCycle }), "missing cycle on '\(cyclicName)'")
        }
        #expect(firstReport.formulaAnalyses["clean"]?.isLocallyClean == true)
        #expect(firstReport.formulaAnalyses["clean"]?.resolvedLeafQueries == ["errors"])

        // Editing a named formula draft that introduces a new cycle reports it immediately.
        let draftAnalysis = DashboardFormulaLinter.analyze(
            "entry + 1",
            symbols: DashboardFormulaSymbols(
                queries: ["errors"],
                formulas: ["entry": "base * 2", "base": "errors"]
            ),
            editingFormulaName: "base"
        )
        #expect(draftAnalysis.diagnostics.contains(where: { $0.kind == .referenceCycle }))
    }

    @Test("Reports formulas that resolve to no declared query directly or transitively")
    func reportsFormulasWithNoDeclaredQuery() {
        let symbols = DashboardFormulaSymbols(
            queries: ["errors"],
            formulas: [
                "constant_only": "100 / 2",
                "wrapper": "constant_only * 3",
                "valid": "errors * 100",
            ]
        )

        let constantAnalysis = DashboardFormulaLinter.analyze("100 / 2", symbols: symbols)
        #expect(constantAnalysis.diagnostics.map(\.kind) == [.noDeclaredQuery])

        let wrapperAnalysis = DashboardFormulaLinter.analyze("wrapper + 1", symbols: symbols)
        #expect(wrapperAnalysis.diagnostics.map(\.kind) == [.noDeclaredQuery])

        let report = DashboardFormulaLinter.lintBoard(symbols: symbols)
        #expect(report.formulaAnalyses["constant_only"]?.diagnostics.map(\.kind) == [.noDeclaredQuery])
        #expect(report.formulaAnalyses["wrapper"]?.diagnostics.map(\.kind) == [.noDeclaredQuery])
        #expect(report.formulaAnalyses["valid"]?.isLocallyClean == true)
    }

    @Test("Parse- and fold-invalid formulas remain declared in graph without emitting spurious downstream errors")
    func invalidFormulasStayDeclaredWithoutGraphEdges() {
        let parseBrokenSymbols = DashboardFormulaSymbols(
            queries: ["q"],
            formulas: ["broken": "q +", "wrapper": "broken"]
        )
        let parseReport = DashboardFormulaLinter.lintBoard(symbols: parseBrokenSymbols)
        #expect(parseReport.formulaAnalyses["broken"]?.diagnostics.map(\.kind) == [.unexpectedEndOfInput])
        #expect(parseReport.formulaAnalyses["wrapper"]?.diagnostics.isEmpty == true)
        #expect(parseReport.graph.directFormulas["wrapper"] == ["broken"])

        let inlineAnalysis = DashboardFormulaLinter.analyze("broken + q", symbols: parseBrokenSymbols)
        #expect(inlineAnalysis.diagnostics.isEmpty)
        #expect(inlineAnalysis.directFormulaReferences == ["broken"])

        let foldBrokenSymbols = DashboardFormulaSymbols(
            queries: ["q"],
            formulas: ["a": "b / 0", "b": "a + q"]
        )
        let foldReport = DashboardFormulaLinter.lintBoard(symbols: foldBrokenSymbols)
        #expect(foldReport.formulaAnalyses["a"]?.diagnostics.map(\.kind) == [.divisionByZero])
        #expect(foldReport.formulaAnalyses["b"]?.diagnostics.isEmpty == true)
        #expect(foldReport.graph.cycles.isEmpty)
        #expect(!foldReport.graph.cyclicFormulas.contains("b"))
    }

    @Test("Completion candidates exclude self, indirect cycles, already-cyclic, reserved, and colliding names")
    func completionCandidatesAreCycleSafeAndLegal() {
        let symbols = DashboardFormulaSymbols(
            queries: ["errors", "total", "sum", "clash"],
            formulas: [
                "base_rate": "errors / total",
                "percent_rate": "base_rate * 100",
                "summary": "percent_rate + 1",
                "loop_a": "loop_b + 1",
                "loop_b": "loop_a + 1",
                "clash": "errors + 1",
                "Max": "errors + 1",
            ]
        )

        // When editing `base_rate`:
        // - `base_rate` (self), `percent_rate` (depends on base_rate), `summary` (transitively depends on base_rate),
        //   `loop_a`, `loop_b` (already cyclic), `sum`, `Max` (reserved), and formula `clash` (colliding) are excluded.
        // - `clash` query, `errors`, `total` remain legal query candidates.
        let editingBase = DashboardFormulaLinter.completionCandidates(
            symbols: symbols,
            editingFormulaName: "base_rate"
        )
        #expect(
            editingBase == [
                DashboardFormulaCompletionCandidate(name: "clash", kind: .query),
                DashboardFormulaCompletionCandidate(name: "errors", kind: .query),
                DashboardFormulaCompletionCandidate(name: "total", kind: .query),
            ]
        )

        // When editing a widget formula (no editingFormulaName), acyclic formulas are legal candidates.
        let widgetCompletions = DashboardFormulaLinter.completionCandidates(
            symbols: symbols,
            editingFormulaName: nil
        )
        #expect(
            widgetCompletions.map(\.name) == [
                "base_rate",
                "clash",
                "errors",
                "percent_rate",
                "summary",
                "total",
            ]
        )

        // Prefix filtering matches case-insensitively and ranks exact case first.
        let prefixed = DashboardFormulaLinter.completionCandidates(
            symbols: DashboardFormulaSymbols(queries: ["Err", "errors", "total"]),
            prefix: "err"
        )
        #expect(prefixed.map(\.name) == ["errors", "Err"])
    }

    @Test("Debounced live analyzer supersedes rapid edits and cancels cleanly without network calls")
    func liveAnalyzerDebouncesAndCancelsCleanly() async {
        let symbols = DashboardFormulaSymbols(queries: ["errors", "total"])

        // The gate replaces the debounce timer so supersession is ordered by arrival, not elapsed time:
        // both edits are parked inside their debounce wait before either is allowed to proceed.
        let debounceGate = FakeSuspensionGate()
        let analyzer = DashboardFormulaLiveAnalyzer(
            debounceInterval: DashboardFormulaLiveAnalyzer.defaultDebounceInterval,
            sleep: { _ in try await debounceGate.wait() }
        )

        let supersededTask = Task {
            await analyzer.analyzeDebounced(expressionText: "errors /", symbols: symbols)
        }
        await debounceGate.waitUntilArrivals(atLeast: 1)
        let latestTask = Task {
            await analyzer.analyzeDebounced(
                expressionText: "errors / total * 100",
                symbols: symbols,
                completionPrefix: "tot"
            )
        }
        await debounceGate.waitUntilArrivals(atLeast: 2)
        debounceGate.open()

        let firstResult = await supersededTask.value
        let latestResult = await latestTask.value

        #expect(firstResult == nil)
        #expect(latestResult?.analysis.isLocallyClean == true)
        #expect(latestResult?.analysis.resolvedLeafQueries == ["errors", "total"])
        #expect(latestResult?.completions.map(\.name) == ["total"])

        // Cancellation before debounce fires yields nil.
        let cancellationGate = FakeSuspensionGate()
        let cancellationAnalyzer = DashboardFormulaLiveAnalyzer(
            debounceInterval: DashboardFormulaLiveAnalyzer.defaultDebounceInterval,
            sleep: { _ in try await cancellationGate.wait() }
        )
        let cancelledTask = Task {
            await cancellationAnalyzer.analyzeDebounced(expressionText: "errors", symbols: symbols)
        }
        await cancellationGate.waitUntilArrivals(atLeast: 1)
        cancelledTask.cancel()
        #expect(await cancelledTask.value == nil)
    }
}
