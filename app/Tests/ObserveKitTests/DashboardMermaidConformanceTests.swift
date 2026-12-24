// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Mermaid Conformance")
struct DashboardMermaidConformanceTests {
    private static func loadCorpus() throws -> MermaidConformanceCorpus {
        let rawData = try ObserveContractFixtures.rawMermaidConformanceData()
        return try JSONDecoder().decode(MermaidConformanceCorpus.self, from: rawData)
    }

    @Test("Bundled iOS Mermaid conformance corpus is byte-identical to Go sdk/go/dashboard/mermaid/testdata")
    func corpusMatchesGoFixtureByteForByte() throws {
        let bundledData = try ObserveContractFixtures.rawMermaidConformanceData()
        let repoRootURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let goFixtureURL =
            repoRootURL
            .appendingPathComponent("sdk/go/dashboard/mermaid/testdata/conformance_v1.json")

        let goData = try Data(contentsOf: goFixtureURL)
        #expect(bundledData == goData)
    }

    @Test("Accepted diagrams, limits, models, and target inventories match the shared conformance corpus")
    func matchesAcceptedCorpusAndLimits() throws {
        let corpus = try Self.loadCorpus()
        #expect(corpus.version == 1)
        #expect(corpus.accepted.count + corpus.rejected.count >= 80)

        let defaults = DashboardMermaidLimits.default
        #expect(corpus.limits.maxSourceBytes == defaults.maxSourceBytes)
        #expect(corpus.limits.maxLines == defaults.maxLines)
        #expect(corpus.limits.maxNodes == defaults.maxNodes)
        #expect(corpus.limits.maxEdges == defaults.maxEdges)
        #expect(corpus.limits.maxNestingDepth == defaults.maxNestingDepth)
        #expect(corpus.limits.maxLabelBytes == defaults.maxLabelBytes)
        #expect(corpus.limits.maxIdentifierBytes == defaults.maxIdentifierBytes)

        for testCase in corpus.accepted {
            let detected = try DashboardMermaidParser.detect(testCase.input)
            #expect(detected.syntax.rawValue == testCase.syntax, "detect syntax mismatch for '\(testCase.name)'")
            #expect(detected.headerKeyword == testCase.headerKeyword, "detect header mismatch for '\(testCase.name)'")

            let doc = try DashboardMermaidParser.parse(testCase.input)
            #expect(doc.syntax.rawValue == testCase.syntax, "syntax mismatch for '\(testCase.name)'")
            #expect(doc.headerKeyword == testCase.headerKeyword, "header mismatch for '\(testCase.name)'")

            let metrics = Self.documentMetrics(doc)
            #expect(metrics.direction == testCase.direction, "direction mismatch for '\(testCase.name)'")
            #expect(metrics.nodeCount == testCase.nodeCount, "nodeCount mismatch for '\(testCase.name)'")
            #expect(metrics.edgeCount == testCase.edgeCount, "edgeCount mismatch for '\(testCase.name)'")

            let actualBindable = doc.targets.bindable.map {
                MermaidCorpusTarget(id: $0.id, kind: $0.kind.rawValue)
            }
            #expect(actualBindable == testCase.bindableTargets, "bindable targets mismatch for '\(testCase.name)'")

            let actualAmbiguous = doc.targets.ambiguous.map {
                MermaidCorpusAmbiguousTarget(id: $0.id, kind: $0.kind.rawValue, spanCount: $0.spans.count)
            }
            #expect(actualAmbiguous == testCase.ambiguousTargets, "ambiguous targets mismatch for '\(testCase.name)'")

            let scalarCount = testCase.input.unicodeScalars.count
            for target in doc.targets.bindable {
                Self.assertValidSpan(target.span, scalarCount: scalarCount, text: testCase.input)
            }
            for target in doc.targets.ambiguous {
                for span in target.spans {
                    Self.assertValidSpan(span, scalarCount: scalarCount, text: testCase.input)
                }
            }
        }
    }

    @Test("Rejected diagrams match exact diagnostic kinds and rune/line/column spans")
    func matchesRejectedCorpus() throws {
        let corpus = try Self.loadCorpus()
        for testCase in corpus.rejected {
            let expectedKind = try #require(
                DashboardMermaidDiagnosticKind(rawValue: testCase.kind),
                "Unknown diagnostic kind '\(testCase.kind)'"
            )
            let diagnostic = try expectMermaidDiagnostic {
                _ = try DashboardMermaidParser.parse(testCase.input)
            }
            #expect(diagnostic.kind == expectedKind, "kind mismatch for '\(testCase.name)'")
            #expect(diagnostic.span.startLine == testCase.startLine, "startLine mismatch for '\(testCase.name)'")
            #expect(diagnostic.span.startColumn == testCase.startColumn, "startColumn mismatch for '\(testCase.name)'")
            #expect(diagnostic.span.startOffset == testCase.startOffset, "startOffset mismatch for '\(testCase.name)'")
            #expect(diagnostic.span.endOffset == testCase.endOffset, "endOffset mismatch for '\(testCase.name)'")
            if diagnostic.span.startOffset != DashboardMermaidSpan.noPosition {
                Self.assertValidSpan(
                    diagnostic.span,
                    scalarCount: testCase.input.unicodeScalars.count,
                    text: testCase.input
                )
            }
        }
    }

    @Test("UTF-8 byte cap is enforced before scalar count and hard limits cannot be bypassed")
    func enforcesByteLimitBeforeScalarCountAndClampsOptions() throws {
        let multibyteOverLimit = String(repeating: "\u{2013}", count: 10923)
        #expect(multibyteOverLimit.utf8.count > DashboardMermaidLimits.default.maxSourceBytes)
        #expect(multibyteOverLimit.unicodeScalars.count < DashboardMermaidLimits.default.maxSourceBytes)

        let diag = try expectMermaidDiagnostic {
            _ = try DashboardMermaidParser.parse(multibyteOverLimit)
        }
        #expect(diag.kind == .sourceTooLarge)
        #expect(diag.span.startOffset == DashboardMermaidSpan.noPosition)

        let bypassDiag = try expectMermaidDiagnostic {
            _ = try DashboardMermaidParser.parse(
                multibyteOverLimit,
                options: DashboardMermaidOptions(limits: DashboardMermaidLimits(maxSourceBytes: 1_000_000))
            )
        }
        #expect(bypassDiag.kind == .sourceTooLarge)

        let leftNodes = (0..<17).map { "a\($0)" }.joined(separator: " & ")
        let rightNodes = (0..<16).map { "b\($0)" }.joined(separator: " & ")
        let fanout = "flowchart LR\n  \(leftNodes) --> \(rightNodes)\n"
        let edgeDiag = try expectMermaidDiagnostic {
            _ = try DashboardMermaidParser.parse(fanout)
        }
        #expect(edgeDiag.kind == .tooManyEdges)

        let lines501 = "flowchart LR\n" + String(repeating: "  %% c\n", count: 500)
        let lineDiag = try expectMermaidDiagnostic {
            _ = try DashboardMermaidParser.parse(lines501)
        }
        #expect(lineDiag.kind == .tooManyLines)
        #expect(lineDiag.span.startLine == 501)
    }

    @Test("Span conversion safely highlights composed Unicode grapheme clusters and ZWJ emoji without trapping")
    func spanConversionHandlesComposedUnicodeSafely() throws {
        let family = "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}\u{200D}\u{1F466}"
        let source = "flowchart LR\n  a[e\u{0301} \(family) <script>x</script>] --> b\n"

        let diag = try expectMermaidDiagnostic {
            _ = try DashboardMermaidParser.parse(source)
        }
        #expect(diag.kind == .forbiddenHTML)
        let range = try #require(diag.stringRange(in: source))
        #expect(String(source[range]) == "<script>")

        let zwjIndex = try #require(source.unicodeScalars.firstIndex(of: "\u{200D}"))
        let zwjOffset = source.unicodeScalars.distance(from: source.unicodeScalars.startIndex, to: zwjIndex)
        let emojiSpan = DashboardMermaidSpan(
            startOffset: zwjOffset,
            endOffset: zwjOffset + 1,
            startLine: 2,
            startColumn: 1,
            endLine: 2,
            endColumn: 2
        )
        let emojiRange = try #require(emojiSpan.stringRange(in: source))
        #expect(String(source[emojiRange]) == family)
    }

    @Test("Public Mermaid models conform to Sendable and value equality")
    func sendableAndEquatableAPIContract() throws {
        let source = "flowchart LR\n  api[Checkout API] orders@--> db[(Orders)]\n"
        let docA = try DashboardMermaidParser.parse(source)
        let docB = try DashboardMermaidParser.parse(source)
        #expect(docA == docB)

        func requireSendable<T: Sendable>(_: T) {}
        requireSendable(docA)
        requireSendable(docA.targets)
        requireSendable(DashboardMermaidLimits.default)
        requireSendable(DashboardMermaidDiagnostic(kind: .empty, message: "empty"))
    }

    @Test("Seeded randomized adversarial inputs never trap and always emit valid in-bounds spans")
    func randomizedAdversarialInputsStayBoundedAndSafe() {
        let headers = [
            "flowchart LR\n", "graph TD\n", "architecture-beta\n", "sequenceDiagram\n",
            "stateDiagram-v2\n", "%%{init:{}}%%\n", "---\n", "",
        ]
        let fragments = [
            "A", "B", "api", "db", "-->", "orders@-->", "->>", "<<-->>", "--", "{", "}", "[", "]",
            "(", ")", "\"", "`", ":", ";", "&", "<script>", "<br/>", "%% observe-id: x", "end",
            "subgraph s", "group g(cloud)[G]", "service a(server)[A] in g", "a:R -- L:a",
            "state S {", "[*] --> A", "e\u{0301}", "\u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F467}",
            "\n", " ", ":::cls", "@{ shape: cyl }", "click A", "link A: x",
        ]
        var rng = MermaidSplitMix64(seed: 0x0B5E_4E47_0476)

        for _ in 0..<600 {
            var input = headers[rng.nextInt(upperBound: headers.count)]
            let count = rng.nextInt(upperBound: 28)
            for _ in 0..<count {
                input.append(fragments[rng.nextInt(upperBound: fragments.count)])
            }
            let scalarCount = input.unicodeScalars.count
            do {
                let doc = try DashboardMermaidParser.parse(input)
                for target in doc.targets.bindable {
                    Self.assertValidSpan(target.span, scalarCount: scalarCount, text: input)
                }
                for target in doc.targets.ambiguous {
                    for span in target.spans {
                        Self.assertValidSpan(span, scalarCount: scalarCount, text: input)
                    }
                }
            } catch let diag as DashboardMermaidDiagnostic {
                if diag.span.startOffset != DashboardMermaidSpan.noPosition {
                    Self.assertValidSpan(diag.span, scalarCount: scalarCount, text: input)
                }
            } catch {
                Issue.record("Unexpected non-DashboardMermaidDiagnostic error: \(error)")
            }
        }
    }
}

extension DashboardMermaidConformanceTests {
    private static func documentMetrics(_ doc: DashboardMermaidDocument) -> MermaidDocumentMetrics {
        switch doc.syntax {
        case .flowchart:
            guard let model = doc.flowchart else {
                return MermaidDocumentMetrics(direction: "", nodeCount: 0, edgeCount: 0)
            }
            return MermaidDocumentMetrics(
                direction: model.direction,
                nodeCount: model.nodes.count,
                edgeCount: model.edges.count
            )
        case .architecture:
            guard let model = doc.architecture else {
                return MermaidDocumentMetrics(direction: "", nodeCount: 0, edgeCount: 0)
            }
            let nodes = model.groups.count + model.services.count + model.junctions.count
            return MermaidDocumentMetrics(direction: "", nodeCount: nodes, edgeCount: model.edges.count)
        case .sequence:
            guard let model = doc.sequence else {
                return MermaidDocumentMetrics(direction: "", nodeCount: 0, edgeCount: 0)
            }
            return MermaidDocumentMetrics(
                direction: "",
                nodeCount: model.participants.count,
                edgeCount: countSequenceMessages(model.statements)
            )
        case .state:
            guard let model = doc.state else {
                return MermaidDocumentMetrics(direction: "", nodeCount: 0, edgeCount: 0)
            }
            return MermaidDocumentMetrics(
                direction: model.direction,
                nodeCount: model.states.count,
                edgeCount: model.transitions.count
            )
        }
    }

    private static func countSequenceMessages(_ statements: [DashboardMermaidSequenceStatement]) -> Int {
        var total = 0
        for stmt in statements {
            switch stmt {
            case .message:
                total += 1
            case .rect(let rect):
                total += countSequenceMessages(rect.statements)
            case .fragment(let fragment):
                for section in fragment.sections {
                    total += countSequenceMessages(section.statements)
                }
            case .note, .activation, .autonumber:
                break
            }
        }
        return total
    }

    private static func assertValidSpan(_ span: DashboardMermaidSpan, scalarCount: Int, text: String) {
        #expect(span.startOffset >= 0 && span.startOffset <= scalarCount)
        #expect(span.endOffset >= span.startOffset && span.endOffset <= scalarCount)
        #expect(span.startLine >= 1 && span.startColumn >= 1)
        #expect(span.endLine >= span.startLine && span.endColumn >= 1)
        if let range = span.stringRange(in: text) {
            #expect(range.lowerBound >= text.startIndex)
            #expect(range.upperBound <= text.endIndex)
        } else {
            Issue.record("Expected valid stringRange for span \(span)")
        }
    }

    private func expectMermaidDiagnostic(_ operation: () throws -> Void) throws -> DashboardMermaidDiagnostic {
        do {
            try operation()
            Issue.record("Expected DashboardMermaidDiagnostic")
            throw DashboardMermaidDiagnostic(kind: .syntaxError, message: "missing expected diagnostic")
        } catch let diagnostic as DashboardMermaidDiagnostic {
            return diagnostic
        }
    }
}
