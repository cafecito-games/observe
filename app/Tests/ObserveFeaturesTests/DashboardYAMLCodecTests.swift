// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard YAML Safe Parser")
struct DashboardYAMLCodecTests {
    @Test("Enforces bounded byte size before parsing")
    func enforcesBoundedByteSize() throws {
        let smallLimits = DashboardYAMLLimits(maxBytes: 32, maxDepth: 16, maxNodes: 100)
        let fits = "version: 1\ntitle: ok\n"
        #expect(fits.utf8.count <= 32)
        let parsed = try DashboardYAMLCodec.parseToJSONObject(fits, limits: smallLimits)
        #expect(parsed["version"] == .integer(1))

        let oversized = "version: 1\ntitle: " + String(repeating: "a", count: 40)
        let error = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject(oversized, limits: smallLimits)
        }
        #expect(error.primaryDiagnostic?.kind == .payloadTooLarge)
        #expect(error.primaryDiagnostic?.location == DashboardYAMLLocation(line: 1, column: 1))
    }

    @Test("Enforces bounded nesting depth and node count")
    func enforcesDepthAndNodeLimits() throws {
        let depthLimits = DashboardYAMLLimits(maxBytes: 4096, maxDepth: 4, maxNodes: 500)
        let flowError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("a: [[[[[1]]]]]\n", limits: depthLimits)
        }
        #expect(flowError.primaryDiagnostic?.kind == .maxDepthExceeded)

        let deepBlock = "a:\n  b:\n    c:\n      d:\n        e: 1\n"
        let blockError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject(deepBlock, limits: depthLimits)
        }
        #expect(blockError.primaryDiagnostic?.kind == .maxDepthExceeded)

        let nodeLimits = DashboardYAMLLimits(maxBytes: 4096, maxDepth: 16, maxNodes: 5)
        let nodeError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("a: 1\nb: 2\nc: 3\nd: 4\n", limits: nodeLimits)
        }
        #expect(nodeError.primaryDiagnostic?.kind == .maxNodesExceeded)
    }

    @Test("Rejects empty documents, non-mapping roots, and multiple documents with locations")
    func rejectsInvalidDocumentShapes() throws {
        for emptyInput in ["", "   \n\t\n", "# comment only\n", "null\n", "~\n", "---\n"] {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject(emptyInput)
            }
            #expect(error.primaryDiagnostic?.kind == .emptyDocument)
        }

        for nonMapping in ["- item1\n- item2\n", "\"just a string\"\n", "42\n", "true\n"] {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject(nonMapping)
            }
            #expect(error.primaryDiagnostic?.kind == .nonMappingRoot)
            #expect(error.primaryDiagnostic?.location != nil)
        }

        let multiDoc = "version: 1\ndashboard: board-a\n---\nversion: 1\ndashboard: board-b\n"
        let multiError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject(multiDoc)
        }
        #expect(multiError.primaryDiagnostic?.kind == .multipleDocuments)
        #expect(multiError.primaryDiagnostic?.location?.line == 3)

        let parsed = try DashboardYAMLCodec.parseToJSONObject("---\nversion: 1\ndashboard: board-a\n...\n")
        #expect(parsed["dashboard"] == .string("board-a"))
    }

    @Test("Rejects duplicate mapping keys at root and nested depths")
    func rejectsDuplicateMappingKeysAtEveryDepth() throws {
        let rootError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("version: 1\ntitle: First\ntitle: Second\n")
        }
        #expect(rootError.primaryDiagnostic?.kind == .duplicateKey)
        #expect(rootError.primaryDiagnostic?.location != nil)

        let nestedDuplicate = """
            version: 1
            queries:
              latency:
                where:
                  env: prod
                  env: staging
            """
        let nestedError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject(nestedDuplicate)
        }
        #expect(nestedError.primaryDiagnostic?.kind == .duplicateKey)
        #expect(nestedError.primaryDiagnostic?.location != nil)
    }

    @Test("Rejects non-string mapping keys while accepting quoted string keys")
    func rejectsNonStringKeys() throws {
        let nonStringCases = [
            "1: one\n",
            "true: yes\n",
            "null: nothing\n",
            "~: tilde\n",
            "1.5: float\n",
            "[a, b]: complex\n",
            "{a: 1}: complex\n",
        ]
        for yaml in nonStringCases {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject(yaml)
            }
            #expect(error.primaryDiagnostic?.kind == .nonStringKey, "Expected nonStringKey for: \(yaml)")
            #expect(error.primaryDiagnostic?.location != nil)
        }

        let parsed = try DashboardYAMLCodec.parseToJSONObject("\"1\": one\n\"true\": two\n'null': three\n")
        #expect(parsed["1"] == .string("one"))
        #expect(parsed["true"] == .string("two"))
        #expect(parsed["null"] == .string("three"))
    }

    @Test("Rejects anchors, aliases, billion-laughs bombs, merge keys, and explicit/custom tags")
    func rejectsAnchorsAliasesMergeKeysAndTags() throws {
        let anchorError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("title: &ref Checkout\n")
        }
        #expect(anchorError.primaryDiagnostic?.kind == .anchorOrAliasNotAllowed)
        #expect(anchorError.primaryDiagnostic?.location == DashboardYAMLLocation(line: 1, column: 8))

        let aliasBomb = """
            a: &a [1, 1, 1, 1, 1, 1, 1, 1, 1, 1]
            b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]
            c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]
            d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]
            e: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]
            """
        let bombError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject(aliasBomb)
        }
        #expect(bombError.primaryDiagnostic?.kind == .anchorOrAliasNotAllowed)
        #expect(bombError.primaryDiagnostic?.location == DashboardYAMLLocation(line: 1, column: 4))

        let mergeError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("<<: {a: 1}\n")
        }
        #expect(mergeError.primaryDiagnostic?.kind == .unsupportedScalar)

        let tagCases = [
            "value: !custom foo\n",
            "value: !!binary R0lGODlh\n",
            "value: !!timestamp 2026-12-09\n",
            "value: !!str hello\n",
            "value: !<tag:example.com,2000:widget> foo\n",
            "%TAG !e! tag:example.com,2000:\n---\nvalue: 1\n",
        ]
        for yaml in tagCases {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject(yaml)
            }
            #expect(error.primaryDiagnostic?.kind == .customTagNotAllowed, "Expected customTagNotAllowed for: \(yaml)")
            #expect(error.primaryDiagnostic?.location != nil)
        }
    }

    @Test("Allows formulas with *, &, ! and markdown block scalars with **bold**")
    func allowsSafeFormulasAndMarkdownBlockScalars() throws {
        let yaml = """
            version: 1
            title: Latency & Errors !
            formula: errors / total * 100
            markdown: |
              **p99** is elevated.
              - *Check upstream*
              - &amp; !important

            """
        let parsed = try DashboardYAMLCodec.parseToJSONObject(yaml)
        #expect(parsed["title"] == .string("Latency & Errors !"))
        #expect(parsed["formula"] == .string("errors / total * 100"))
        #expect(parsed["markdown"] == .string("**p99** is elevated.\n- *Check upstream*\n- &amp; !important\n"))

        // Digits in block-scalar header comments must never be mistaken for indentation indicators.
        let commentedBlock = """
            note_literal: | # Markdown 9
              **p99** is elevated.
            note_strip: |- # Runbook v2
              *Check upstream*
            note_folded: > # Folded 8
              **bold** text
            note_explicit: |2 # indent 2, ignore 9
                **indented**

            """
        let parsedCommented = try DashboardYAMLCodec.parseToJSONObject(commentedBlock)
        #expect(parsedCommented["note_literal"] == .string("**p99** is elevated.\n"))
        #expect(parsedCommented["note_strip"] == .string("*Check upstream*"))
        #expect(parsedCommented["note_folded"] == .string("**bold** text\n"))
        #expect(parsedCommented["note_explicit"] == .string("  **indented**\n"))
    }

    @Test("Rejects non-finite floats, unquoted timestamps, Int64 overflow, and legacy leading-zero ints")
    func rejectsUnsafeScalars() throws {
        for nonFinite in [".nan", ".NaN", ".NAN", ".inf", "+.inf", "-.inf", ".Inf", "1e309", "-1e309"] {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject("value: \(nonFinite)\n")
            }
            #expect(error.primaryDiagnostic?.kind == .nonFiniteNumber)
        }

        for timestamp in ["2026-12-09", "2026-12-09T10:20:30Z", "2026-12-09 10:20:30+02:00"] {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject("when: \(timestamp)\n")
            }
            #expect(error.primaryDiagnostic?.kind == .unsupportedScalar)
        }

        for overflowInt in ["9223372036854775808", "-9223372036854775809", "0x8000000000000000"] {
            let error = try expectYAMLParseError {
                _ = try DashboardYAMLCodec.parseToJSONObject("big: \(overflowInt)\n")
            }
            #expect(error.primaryDiagnostic?.kind == .integerOutOfRange)
        }

        let leadingZeroError = try expectYAMLParseError {
            _ = try DashboardYAMLCodec.parseToJSONObject("code: 0755\n")
        }
        #expect(leadingZeroError.primaryDiagnostic?.kind == .unsupportedScalar)
    }

    @Test("Parses valid YAML 1.2 scalars and preserves YAML 1.1 keyword strings")
    func parsesValidCoreSchemaScalars() throws {
        let validScalars = """
            zero: 0
            neg: -42
            max_i64: 9223372036854775807
            min_i64: -9223372036854775808
            hex_val: 0x10
            oct_val: 0o10
            flt: 3.25
            sci: 1.5e-3
            flag_t: true
            flag_f: false
            empty_null: null
            tilde_null: ~
            yaml11_yes: yes
            yaml11_off: off
            dim_time: 22:00
            quoted_date: "2026-12-09"
            quoted_oct: "0755"
            """
        let parsed = try DashboardYAMLCodec.parseToJSONObject(validScalars)
        #expect(parsed["zero"] == .integer(0))
        #expect(parsed["neg"] == .integer(-42))
        #expect(parsed["max_i64"] == .integer(Int64.max))
        #expect(parsed["min_i64"] == .integer(Int64.min))
        #expect(parsed["hex_val"] == .integer(16))
        #expect(parsed["oct_val"] == .integer(8))
        #expect(parsed["flt"] == .double(3.25))
        #expect(parsed["sci"] == .double(0.0015))
        #expect(parsed["flag_t"] == .bool(true))
        #expect(parsed["flag_f"] == .bool(false))
        #expect(parsed["empty_null"] == .null)
        #expect(parsed["tilde_null"] == .null)
        #expect(parsed["yaml11_yes"] == .string("yes"))
        #expect(parsed["yaml11_off"] == .string("off"))
        #expect(parsed["dim_time"] == .string("22:00"))
        #expect(parsed["quoted_date"] == .string("2026-12-09"))
        #expect(parsed["quoted_oct"] == .string("0755"))
    }
}

private func expectYAMLParseError(_ body: () throws -> Void) throws -> DashboardYAMLParseError {
    do {
        try body()
        Issue.record("Expected DashboardYAMLParseError to be thrown.")
        return DashboardYAMLParseError(
            DashboardYAMLDiagnostic(kind: .syntaxError, message: "missing expected error")
        )
    } catch let error as DashboardYAMLParseError {
        return error
    }
}
