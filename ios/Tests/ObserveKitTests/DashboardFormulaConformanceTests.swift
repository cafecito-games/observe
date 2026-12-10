// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

private struct FormulaCorpusLimits: Decodable {
    let maxExpressionBytes: Int
    let maxNestingDepth: Int

    enum CodingKeys: String, CodingKey {
        case maxExpressionBytes = "max_expression_bytes"
        case maxNestingDepth = "max_nesting_depth"
    }
}

private struct FormulaCorpusAcceptedCase: Decodable {
    let name: String
    let input: String
    let canonical: String
    let folded: String
    let refs: [String]
    let hasDivision: Bool

    enum CodingKeys: String, CodingKey {
        case name, input, canonical, folded, refs
        case hasDivision = "has_division"
    }
}

private struct FormulaCorpusRejectedCase: Decodable {
    let name: String
    let input: String
    let stage: String
    let kind: String
    let position: Int
    let length: Int
}

private struct FormulaCorpusRefIssueCase: Decodable, Equatable {
    let name: String
    let kind: String
}

private struct FormulaCorpusClassifyRefsCase: Decodable {
    let name: String
    let input: String
    let leaves: [String]
    let formulas: [String]
    let expectedLeaves: [String]
    let expectedFormulas: [String]
    let expectedIssues: [FormulaCorpusRefIssueCase]

    enum CodingKeys: String, CodingKey {
        case name, input, leaves, formulas
        case expectedLeaves = "expected_leaves"
        case expectedFormulas = "expected_formulas"
        case expectedIssues = "expected_issues"
    }
}

private struct FormulaCorpusGraphCase: Decodable {
    let name: String
    let leaves: [String]
    let formulas: [String: String]
    let expectedOrder: [String]
    let expectedCycles: [[String]]
    let expectedCyclic: [String]
    let expectedLeaves: [String: [String]]
    let expectedIssues: [String: [FormulaCorpusRefIssueCase]]

    enum CodingKeys: String, CodingKey {
        case name, leaves, formulas
        case expectedOrder = "expected_order"
        case expectedCycles = "expected_cycles"
        case expectedCyclic = "expected_cyclic"
        case expectedLeaves = "expected_leaves"
        case expectedIssues = "expected_issues"
    }
}

private struct FormulaConformanceCorpus: Decodable {
    let version: Int
    let limits: FormulaCorpusLimits
    let reservedNames: [String]
    let accepted: [FormulaCorpusAcceptedCase]
    let rejected: [FormulaCorpusRejectedCase]
    let classifyRefs: [FormulaCorpusClassifyRefsCase]
    let graphs: [FormulaCorpusGraphCase]

    enum CodingKeys: String, CodingKey {
        case version, limits, accepted, rejected, graphs
        case reservedNames = "reserved_names"
        case classifyRefs = "classify_refs"
    }
}

private struct SplitMix64 {
    private var state: UInt64

    init(seed: UInt64) {
        self.state = seed
    }

    mutating func next() -> UInt64 {
        state &+= 0x9E37_79B9_7F4A_7C15
        var value = state
        value = (value ^ (value >> 30)) &* 0xBF58_476D_1CE4_E5B9
        value = (value ^ (value >> 27)) &* 0x94D0_49BB_1331_11EB
        return value ^ (value >> 31)
    }

    mutating func nextInt(upperBound: Int) -> Int {
        Int(next() % UInt64(upperBound))
    }
}

@Suite("Dashboard Formula Conformance")
struct DashboardFormulaConformanceTests {
    private static func loadCorpus() throws -> FormulaConformanceCorpus {
        let rawData = try ObserveContractFixtures.rawFormulaConformanceData()
        return try JSONDecoder().decode(FormulaConformanceCorpus.self, from: rawData)
    }

    @Test("Bundled iOS formula conformance corpus is byte-identical to Go sdk/go/dashboard/formula/testdata")
    func corpusMatchesGoFixtureByteForByte() throws {
        let bundledData = try ObserveContractFixtures.rawFormulaConformanceData()
        let repoRootURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let goFixtureURL =
            repoRootURL
            .appendingPathComponent("sdk/go/dashboard/formula/testdata/conformance_v1.json")

        let goData = try Data(contentsOf: goFixtureURL)
        #expect(bundledData == goData)
    }

    @Test("Accepted expressions, limits, and reserved names match the shared conformance corpus")
    func matchesAcceptedCorpusAndLimits() throws {
        let corpus = try Self.loadCorpus()
        #expect(corpus.version == 1)
        #expect(corpus.limits.maxExpressionBytes == DashboardFormulaParser.maxExpressionBytes)
        #expect(corpus.limits.maxNestingDepth == DashboardFormulaParser.maxNestingDepth)
        #expect(corpus.reservedNames == DashboardFormulaReservedNames.allNames)

        for testCase in corpus.accepted {
            let parsed = try DashboardFormulaParser.parse(testCase.input)
            #expect(parsed.canonicalDescription == testCase.canonical, "canonical mismatch for '\(testCase.name)'")
            #expect(parsed.referencedIdentifiers == testCase.refs, "refs mismatch for '\(testCase.name)'")
            #expect(parsed.hasDivision == testCase.hasDivision, "hasDivision mismatch for '\(testCase.name)'")

            let folded = try DashboardFormulaFolder.fold(parsed)
            #expect(folded.canonicalDescription == testCase.folded, "folded mismatch for '\(testCase.name)'")
        }
    }

    @Test("Rejected parse and fold expressions match exact diagnostic kinds and rune spans")
    func matchesRejectedCorpus() throws {
        let corpus = try Self.loadCorpus()
        for testCase in corpus.rejected {
            let expectedKind = try #require(
                DashboardFormulaDiagnosticKind(rawValue: testCase.kind),
                "Unknown diagnostic kind '\(testCase.kind)'"
            )
            let diagnostic = try runRejectedStage(testCase)
            #expect(diagnostic.kind == expectedKind, "kind mismatch for '\(testCase.name)'")
            #expect(diagnostic.runeOffset == testCase.position, "position mismatch for '\(testCase.name)'")
            #expect(diagnostic.runeLength == testCase.length, "length mismatch for '\(testCase.name)'")
            if let range = diagnostic.stringRange(in: testCase.input) {
                #expect(range.lowerBound >= testCase.input.startIndex)
                #expect(range.upperBound <= testCase.input.endIndex)
            }
        }
    }

    @Test("Reference classification and dependency graphs match the shared conformance corpus")
    func matchesClassifyRefsAndGraphsCorpus() throws {
        let corpus = try Self.loadCorpus()
        for testCase in corpus.classifyRefs {
            let parsed = try DashboardFormulaParser.parse(testCase.input)
            let classified = DashboardFormulaLinter.classifyReferences(
                parsed,
                leaves: Set(testCase.leaves),
                formulas: Set(testCase.formulas)
            )
            #expect(classified.leaves == testCase.expectedLeaves, "leaves mismatch for '\(testCase.name)'")
            #expect(classified.formulas == testCase.expectedFormulas, "formulas mismatch for '\(testCase.name)'")
            let actualIssues = classified.issues.map {
                FormulaCorpusRefIssueCase(name: $0.name, kind: $0.kind.rawValue)
            }
            #expect(actualIssues == testCase.expectedIssues, "issues mismatch for '\(testCase.name)'")
        }

        for testCase in corpus.graphs {
            var expressions: [String: DashboardFormulaExpression?] = [:]
            for (name, raw) in testCase.formulas {
                expressions[name] = try DashboardFormulaParser.parse(raw)
            }
            let graph = DashboardFormulaLinter.resolveGraph(
                expressions: expressions,
                leaves: Set(testCase.leaves)
            )
            #expect(graph.order == testCase.expectedOrder, "order mismatch for '\(testCase.name)'")
            #expect(graph.cycles == testCase.expectedCycles, "cycles mismatch for '\(testCase.name)'")
            #expect(graph.cyclicFormulas.sorted() == testCase.expectedCyclic, "cyclic mismatch for '\(testCase.name)'")
            for (name, expectedLeaves) in testCase.expectedLeaves {
                #expect(graph.resolvedLeaves[name] == expectedLeaves, "resolved leaves mismatch for '\(name)'")
            }
            #expect(graph.issues.isEmpty == testCase.expectedIssues.isEmpty)
        }
    }

    @Test("UTF-8 byte cap is enforced before Unicode scalar count and deeply chained inputs stay stack-safe")
    func enforcesByteLimitBeforeRuneCountAndHandlesLongChains() throws {
        let multibyteOverLimit = String(repeating: "\u{2013}", count: 1366)
        #expect(multibyteOverLimit.utf8.count > DashboardFormulaParser.maxExpressionBytes)
        #expect(multibyteOverLimit.unicodeScalars.count < DashboardFormulaParser.maxExpressionBytes)

        let multibyteDiag = try expectFormulaDiagnostic { _ = try DashboardFormulaParser.parse(multibyteOverLimit) }
        #expect(multibyteDiag.kind == .tooLong)
        #expect(multibyteDiag.runeOffset == DashboardFormulaDiagnostic.noPosition)

        let exact = String(repeating: "a", count: DashboardFormulaParser.maxExpressionBytes)
        #expect(try DashboardFormulaParser.parse(exact).canonicalDescription == exact)

        let overDiag = try expectFormulaDiagnostic { _ = try DashboardFormulaParser.parse(exact + "a") }
        #expect(overDiag.kind == .tooLong)

        let chained = "a" + String(repeating: "+a", count: 2000)
        let parsedChain = try DashboardFormulaParser.parse(chained)
        #expect(parsedChain.referencedIdentifiers == ["a"])
        let foldedChain = try DashboardFormulaFolder.fold(parsedChain)
        #expect(foldedChain.referencedIdentifiers == ["a"])
        #expect(!foldedChain.canonicalDescription.isEmpty)
    }

    @Test("Span conversion safely highlights composed Unicode grapheme clusters without trapping")
    func spanConversionHandlesComposedUnicodeSafely() throws {
        let family = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}\u{200D}\u{1F466}"
        let composedText = "a + e\u{0301} + \(family) + \u{1F1FA}\u{1F1F8}"

        let diagnostic = try expectFormulaDiagnostic { _ = try DashboardFormulaParser.parse(composedText) }
        #expect(diagnostic.kind == .unexpectedCharacter)
        #expect(diagnostic.runeOffset == 5)
        #expect(diagnostic.runeLength == 1)

        let range = try #require(diagnostic.stringRange(in: composedText))
        #expect(String(composedText[range]) == "e\u{0301}")

        let zwjIndex = try #require(composedText.unicodeScalars.firstIndex(of: "\u{200D}"))
        let zwjOffset = composedText.unicodeScalars.distance(
            from: composedText.unicodeScalars.startIndex,
            to: zwjIndex
        )
        let emojiRange = try #require(
            DashboardFormulaSpan(runeOffset: zwjOffset, runeLength: 1).stringRange(in: composedText)
        )
        #expect(String(composedText[emojiRange]) == family)
    }

    @Test("Randomized adversarial inputs never crash and always return in-bounds rune spans")
    func randomizedAdversarialInputsStayBoundedAndSafe() {
        let alphabet: [String] = [
            "a", "b", "0", "1", "9", ".", "e", "E", "+", "-", "*", "/", "(", ")", ",", " ",
            "\t", "\n", "\u{2013}", "\u{00D7}", "\u{00F7}", "\u{00A0}", "\u{FF08}", "e\u{0301}",
            "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}", "$", "sum", "1e500", "1e-5", "1.2.3",
        ]
        var generator = SplitMix64(seed: 0x0B5E_4E23_8001)
        let symbols = DashboardFormulaSymbols(
            queries: ["a", "b"],
            formulas: ["f1": "a + 1", "f2": "f1 * 2"]
        )

        for _ in 0..<500 {
            let tokenCount = generator.nextInt(upperBound: 40)
            var input = ""
            for _ in 0..<tokenCount {
                input.append(alphabet[generator.nextInt(upperBound: alphabet.count)])
            }
            let analysis = DashboardFormulaLinter.analyze(input, symbols: symbols)
            let scalarCount = input.unicodeScalars.count
            for diagnostic in analysis.diagnostics {
                if let span = diagnostic.span {
                    #expect(span.runeOffset >= 0 && span.runeOffset <= scalarCount)
                    #expect(span.runeLength >= 0 && span.runeOffset + span.runeLength <= scalarCount)
                    #expect(diagnostic.stringRange(in: input) != nil)
                }
            }
        }
    }

    private func runRejectedStage(_ testCase: FormulaCorpusRejectedCase) throws -> DashboardFormulaDiagnostic {
        if testCase.stage == "parse" {
            return try expectFormulaDiagnostic { _ = try DashboardFormulaParser.parse(testCase.input) }
        }
        let parsed = try DashboardFormulaParser.parse(testCase.input)
        return try expectFormulaDiagnostic { _ = try DashboardFormulaFolder.fold(parsed) }
    }

    private func expectFormulaDiagnostic(_ operation: () throws -> Void) throws -> DashboardFormulaDiagnostic {
        do {
            try operation()
            Issue.record("Expected DashboardFormulaDiagnostic")
            throw DashboardFormulaDiagnostic(kind: .unexpectedToken, message: "missing expected diagnostic")
        } catch let diagnostic as DashboardFormulaDiagnostic {
            return diagnostic
        }
    }
}
