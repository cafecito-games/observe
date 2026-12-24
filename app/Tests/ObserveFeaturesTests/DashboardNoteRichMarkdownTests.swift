// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Note Widget — Rich GFM Parsing")
struct DashboardNoteRichMarkdownTests {
    @Test("Checkout runbook reference example parses and preserves GFM structure")
    func parsesCheckoutRunbookReferenceExample() {
        let markdown = """
            ## Triage
            > Check the current release before escalating.

            | Symptom | First check |
            | --- | --- |
            | High p99 | Database pool |
            | HTTP 503 | Upstream health |

            - [ ] Check the latest deployment
            - [ ] Compare with the previous hour
            """

        let document = DashboardNoteMarkdownParser.parse(markdown)
        #expect(!document.isEmpty && !document.isTruncated)
        #expect(document.blocks.count == 4)
        #expect(document.blocks[0] == .heading(level: 2, inlines: [.text("Triage")]))
        #expect(
            document.blocks[1]
                == .blockQuote([.paragraph([.text("Check the current release before escalating.")])])
        )

        if case .table(let table) = document.blocks[2] {
            #expect(table.headers == [[.text("Symptom")], [.text("First check")]])
            #expect(table.rows.count == 2)
            #expect(table.rows[0] == [[.text("High p99")], [.text("Database pool")]])
            #expect(table.rows[1] == [[.text("HTTP 503")], [.text("Upstream health")]])
        } else {
            Issue.record("Expected table block at index 2")
        }

        if case .structuredList(let items) = document.blocks[3] {
            #expect(items.count == 2)
            #expect(items[0].isChecked == false && items[1].isChecked == false)
            #expect(items[0].inlines == [.text("Check the latest deployment")])
        } else {
            Issue.record("Expected structured task list at index 3")
        }

        let summary = document.accessibilitySummary
        #expect(summary.contains("Triage"))
        #expect(summary.contains("Check the current release before escalating."))
        #expect(summary.contains("Symptom, First check; High p99, Database pool; HTTP 503, Upstream health"))
        #expect(summary.contains("Unchecked: Check the latest deployment"))

        let inspection = DashboardNoteTextualParser.inspect(document.sanitizedMarkdown)
        #expect(inspection.hasHeaderIntent && inspection.hasBlockQuoteIntent)
        #expect(inspection.hasTableIntent && inspection.hasUnorderedListIntent)
        #expect(inspection.checkboxDescriptions == ["[ ] ", "[ ] "])
        #expect(inspection.imageURLCount == 0 && inspection.emojiURLCount == 0)
    }

    @Test("Expanded GFM syntax: nested lists, checked/unchecked tasks, thematic breaks, strikethrough, fences, links")
    func parsesExpandedGFMSyntaxAndLinksInStructuredBlocks() {
        let markdown = """
            > Review [Incident Policy](https://docs.example.com/policy) and ~~legacy runbook~~.

            | Area | Link | Notes |
            | :--- | :---: | ---: |
            | API | [API Runbook](https://docs.example.com/api) | `p99 < 800` |

            - [x] Verify [Canary Dashboard](https://docs.example.com/canary)
              - Nested bullet with [Nested Link](https://docs.example.com/nested)
            - [X] Confirm uppercase checked marker
            - [ ] Follow up with [Reference Link][ref-doc]

            1. First ordered step
               - Nested under ordered item

            ---

            ~~~bash
            observe metrics query --metric http.duration
            ~~~

            [ref-doc]: https://docs.example.com/ref-doc
            """

        let document = DashboardNoteMarkdownParser.parse(markdown)
        #expect(!document.isEmpty && !document.isTruncated)

        let expectedLinks = [
            "https://docs.example.com/policy",
            "https://docs.example.com/api",
            "https://docs.example.com/canary",
            "https://docs.example.com/nested",
            "https://docs.example.com/ref-doc",
        ]
        #expect(document.validatedLinks.map(\.absoluteString) == expectedLinks)
        #expect(document.blocks.contains(.thematicBreak))
        #expect(document.blocks.contains(.codeBlock("observe metrics query --metric http.duration")))

        let summary = document.accessibilitySummary
        #expect(summary.contains("Checked: Verify Canary Dashboard"))
        #expect(summary.contains("Checked: Confirm uppercase checked marker"))
        #expect(summary.contains("Unchecked: Follow up with Reference Link"))

        let inspection = DashboardNoteTextualParser.inspect(document.sanitizedMarkdown)
        #expect(inspection.links.map(\.absoluteString) == expectedLinks)
        #expect(inspection.checkboxDescriptions == ["[x] ", "[x] ", "[ ] "])
        #expect(inspection.hasOrderedListIntent && inspection.hasThematicBreakIntent)
    }
}

@Suite("Dashboard Note Widget — Security, Bounds & Malformed Input")
struct DashboardNoteSecurityAndBoundsTests {
    @Test("Hostile links produce zero clickable links across AST, Textual parser, and link activation")
    @MainActor
    func rejectsAllHostileLinksAcrossAllLayers() {
        let hostileMarkdown = """
            - [HTTP](http://docs.example.com/runbook)
            - [JS](javascript:alert(1))
            - [Data](data:text/html,<script>alert(1)</script>)
            - [File](file:///etc/passwd)
            - [Observe](observe://enroll?code=secret)
            - [Mail](mailto:oncall@example.com)
            - [Tel](tel:+15551234567)
            - [ProtoRel](//evil.example/phish)
            - [Relative](/internal/admin)
            - [Creds](https://user:pass@evil.example/phish)
            - [EmptyHost](https://)
            - [BadRef][evil-ref]
            - Autolinks: <http://evil.example/a> <javascript:alert(1)> <mailto:a@b.com>

            [evil-ref]: javascript:alert(2)
            """

        let document = DashboardNoteMarkdownParser.parse(hostileMarkdown)
        #expect(document.validatedLinks.isEmpty)
        #expect(DashboardNoteTextualParser.inspect(document.sanitizedMarkdown).links.isEmpty)
        #expect(DashboardNoteTextualParser.inspect(hostileMarkdown).links.isEmpty)

        let hostileURLs = [
            "http://docs.example.com/runbook", "javascript:alert(1)", "data:text/html,hello",
            "file:///etc/passwd", "observe://enroll?code=secret", "mailto:oncall@example.com",
            "tel:+15551234567", "//evil.example/phish", "/internal/admin",
            "https://user@evil.example/phish", "https://",
        ]
        for rawURL in hostileURLs {
            if let url = URL(string: rawURL) {
                #expect(DashboardNoteWidgetView.resolveLinkActivation(url, openExternalURL: nil) == .discarded)
            }
        }
        #expect(DashboardNoteURLValidator.validatedExternalURL(from: "https://example.com/\nfoo") == nil)
    }

    @Test("Raw HTML, remote images, and math fences are blocked with zero network I/O while code literals remain")
    func stripsRawHTMLAndRemoteImagesWithZeroNetwork() async {
        let hostile = """
            <script>alert("xss")</script>
            <style>body { display: none; }</style>
            <iframe src="https://evil.example/frame"></iframe>
            <object data="https://evil.example/obj"></object>
            <embed src="https://evil.example/emb" />
            <svg onload="alert(1)"/>
            <!-- multi-line
            hidden comment -->
            <img src="https://evil.example/x.png" onerror="alert(1)">
            <a href="javascript:alert(1)">Harmless label</a>
            ![pixel](https://evil.example/pixel.png)
            ![ref-pixel][pixel-ref]

            Keep p99 < 800 and latency < 50ms and inline `<div>` literal.

            ```html
            <script>console.log("literal")</script>
            ```

            ```math
            E = mc^2
            ```

            [pixel-ref]: https://evil.example/ref-pixel.png
            """

        let document = DashboardNoteMarkdownParser.parse(hostile)
        #expect(document.validatedLinks.isEmpty)
        for forbidden in ["alert(", "display: none", "hidden comment", "pixel.png", "```math"] {
            #expect(!document.sanitizedMarkdown.contains(forbidden))
        }
        #expect(document.blocks.contains(.codeBlock("<script>console.log(\"literal\")</script>")))

        let inspection = DashboardNoteTextualParser.inspect(document.sanitizedMarkdown)
        #expect(inspection.imageURLCount == 0 && inspection.emojiURLCount == 0 && !inspection.hasMathCodeBlockIntent)
        #expect(inspection.plainText.contains("p99 < 800") && inspection.plainText.contains("latency < 50ms"))
        #expect(inspection.plainText.contains("<div>"))

        let direct = DashboardNoteTextualParser.inspect("![img](https://evil.example/a.png)\n\n```math\nx^2\n```")
        #expect(direct.imageURLCount == 0 && direct.emojiURLCount == 0 && !direct.hasMathCodeBlockIntent)
        #expect(await DashboardNoteTextualParser.blockedLoaderRejects(URL(string: "https://evil.example/pixel.png")!))
    }

    @Test("Oversized source, block count, and fenced code line limits truncate deterministically")
    func enforcesDisplayBoundsAndTruncationFlags() {
        let oversizedChars = String(repeating: "x", count: DashboardNoteMarkdownParser.maxSourceCharacters + 256)
        let boundedChars = DashboardNoteMarkdownParser.parse(oversizedChars)
        #expect(boundedChars.isTruncated && !boundedChars.isEmpty)

        let manyBlocks = (1...100).map { "## Section \($0)" }.joined(separator: "\n\n")
        let boundedBlocks = DashboardNoteMarkdownParser.parse(manyBlocks)
        #expect(boundedBlocks.isTruncated && boundedBlocks.blocks.count == DashboardNoteMarkdownParser.maxBlocks)

        let longCodeLines = (1...65).map { "line \($0)" }.joined(separator: "\n")
        let boundedCode = DashboardNoteMarkdownParser.parse("```swift\n\(longCodeLines)\n```")
        #expect(boundedCode.isTruncated && boundedCode.sanitizedMarkdown.hasSuffix("\n```"))
        if case .codeBlock(let code) = boundedCode.blocks.first {
            #expect(code.components(separatedBy: "\n").count == DashboardNoteMarkdownParser.maxCodeBlockLines)
        } else {
            Issue.record("Expected truncated codeBlock")
        }
    }

    @Test("Suppressed-only inputs become empty and malformed Markdown parses safely without crashing")
    func handlesEmptySuppressedAndMalformedMarkdown() {
        let emptyInputs: [String?] = [
            nil, "", "   \n\t  ", "<script>evil()</script>",
            "<style>a{}</style><!-- comment -->", "![only image](https://evil.example/img.png)",
        ]
        for input in emptyInputs {
            let document = DashboardNoteMarkdownParser.parse(input)
            #expect(document.isEmpty && document.accessibilitySummary == "Empty note")
        }

        let malformed = """
            | Col A | Col B |
            | --- | --- |
            | only one cell |
            | one | two | three | four |

            Unbalanced **bold and *italic and [broken link(https://example.com

            <!-- unclosed html comment
            still inside unclosed comment
            """
        let malformedDoc = DashboardNoteMarkdownParser.parse(malformed)
        #expect(!malformedDoc.isEmpty)
        if case .table(let table) = malformedDoc.blocks.first {
            #expect(table.rows.count == 2 && table.rows[0].count == 2 && table.rows[1].count == 2)
        } else {
            Issue.record("Expected normalized ragged table")
        }

        let unclosedDoc = DashboardNoteMarkdownParser.parse("~~~sql\nSELECT * FROM metrics\nWHERE latency > 100")
        #expect(!unclosedDoc.isEmpty && unclosedDoc.sanitizedMarkdown.hasSuffix("\n```"))
        #expect(DashboardNoteTextualParser.inspect(malformedDoc.sanitizedMarkdown).hasTableIntent)
    }

    @Test("Suppressed comments and dangerous containers never supply or override reference links")
    func suppressedRegionsNeverRegisterReferenceLinks() {
        let markdown = """
            <!--
            [docs]: https://evil.example/from-comment
            [comment-only]: https://evil.example/comment-only
            -->
            <!-- [inline-comment]: https://evil.example/inline-comment -->
            <script>
            [docs]: https://evil.example/from-script
            [script-only]: https://evil.example/script-only
            </script>
            <style>[style-only]: https://evil.example/style-only</style>
            <embed>
            [embed-only]: https://evil.example/embed-only
            </embed>

            See [legit][docs], [a][comment-only], [b][inline-comment],
            [c][script-only], [d][style-only], [e][embed-only].

            [docs]: https://docs.example.com/runbook
            """

        let document = DashboardNoteMarkdownParser.parse(markdown)
        #expect(document.validatedLinks.map(\.absoluteString) == ["https://docs.example.com/runbook"])

        let inspection = DashboardNoteTextualParser.inspect(document.sanitizedMarkdown)
        #expect(inspection.links.map(\.absoluteString) == ["https://docs.example.com/runbook"])
    }

    @Test("Reference definition lines preserve multiline container suppression transitions")
    func referenceDefinitionLinePreservesMultilineContainerSuppression() {
        let singleLineCommentPrefix = """
            <!-- note -->[docs]: https://docs.example.com <embed>
            [hidden](https://evil.example/hidden)
            </embed>
            See [docs][docs].
            """
        let doc1 = DashboardNoteMarkdownParser.parse(singleLineCommentPrefix)
        #expect(doc1.validatedLinks.map(\.absoluteString) == ["https://docs.example.com"])
        #expect(!doc1.sanitizedMarkdown.contains("hidden"))
        #expect(!doc1.accessibilitySummary.contains("hidden"))

        let multiLineCommentPrefix = """
            <!--
            comment
            -->[docs]: https://docs.example.com <embed>
            [hidden](https://evil.example/hidden)
            </embed>
            See [docs][docs].
            """
        let doc2 = DashboardNoteMarkdownParser.parse(multiLineCommentPrefix)
        #expect(doc2.validatedLinks.map(\.absoluteString) == ["https://docs.example.com"])
        #expect(!doc2.sanitizedMarkdown.contains("hidden"))
        #expect(!doc2.accessibilitySummary.contains("hidden"))
    }

    @Test("Paired embed containers strip their body and yield empty state")
    func pairedEmbedContainersStripBodyToEmptyState() {
        for input in [
            "<embed>hidden content</embed>",
            "<embed src=\"https://evil.example/a\">\nhidden line\n</embed>",
        ] {
            let document = DashboardNoteMarkdownParser.parse(input)
            #expect(document.isEmpty)
            #expect(document.accessibilitySummary == "Empty note")
            #expect(!document.sanitizedMarkdown.contains("hidden"))
        }
    }

    @Test("Images nested inside strikethrough, strong, and emphasis spans are stripped cleanly")
    func stripsImagesNestedInsideFormattedInlineSpans() {
        let suppressedOnlyInputs = [
            "~~![pixel](https://evil.example/pixel.png)~~",
            "**![pixel](https://evil.example/pixel.png)**",
            "***![pixel](https://evil.example/pixel.png)***",
            "*![pixel](https://evil.example/pixel.png)*",
            "_![pixel](https://evil.example/a_b_pixel.png)_",
            "__![pixel](https://evil.example/a_b_pixel.png)__",
            "~~![ref-pixel][img]~~\n\n[img]: https://evil.example/ref.png",
            "**![ref-pixel][img]**\n\n[img]: https://evil.example/ref.png",
            "*![ref-pixel][img]*\n\n[img]: https://evil.example/ref.png",
            "~~**![pixel](https://evil.example/pixel.png)**~~",
            "**~~![pixel](https://evil.example/pixel.png)~~**",
            "**~~*![ref-pixel][img]*~~**\n\n[img]: https://evil.example/ref.png",
            "[**![pixel](https://evil.example/pixel.png)**](https://docs.example.com)",
        ]
        for input in suppressedOnlyInputs {
            let document = DashboardNoteMarkdownParser.parse(input)
            #expect(document.isEmpty, "Expected empty note for: \(input)")
            #expect(document.accessibilitySummary == "Empty note")
            #expect(!document.sanitizedMarkdown.contains("evil.example"))
        }

        let mixed =
            "~~**Old ![pixel](https://evil.example/p.png) note**~~ "
            + "and **Keep ![pixel](https://evil.example/p.png) safe**"
        let mixedDoc = DashboardNoteMarkdownParser.parse(mixed)
        #expect(!mixedDoc.isEmpty)
        #expect(!mixedDoc.sanitizedMarkdown.contains("evil.example"))
        #expect(!mixedDoc.accessibilitySummary.contains("evil.example"))
        #expect(!mixedDoc.accessibilitySummary.contains("**"))
        #expect(mixedDoc.accessibilitySummary.contains("Old") && mixedDoc.accessibilitySummary.contains("safe"))
    }
}
