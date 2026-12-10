// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Deterministic YAML Emitter & Sensitive Redaction")
struct DashboardYAMLEmitterTests {
    @Test("Emits deterministic two-space YAML with stable key order, explicit quoting, and multiline round-trip")
    func emitsDeterministicYAMLAndRoundTripsEdgeStrings() throws {
        let edgeStrings: [String: JSONValue] = [
            "empty": .string(""),
            "bool_true": .string("true"),
            "bool_yes": .string("yes"),
            "bool_off": .string("off"),
            "null_str": .string("null"),
            "tilde": .string("~"),
            "num_int": .string("123"),
            "num_oct": .string("0755"),
            "num_float": .string("3.14"),
            "sexagesimal": .string("22:00"),
            "iso_date": .string("2026-12-09"),
            "non_finite": .string(".inf"),
            "percent": .string("%"),
            "operator": .string(">"),
            "colon_space": .string("key: value"),
            "hash_comment": .string("hello # world"),
            "leading_space": .string(" padded"),
            "trailing_space": .string("padded "),
            "tab_and_slash": .string("a\tb\\c\"d"),
            "multi_no_trailing": .string("line 1\nline 2"),
            "multi_one_trailing": .string("line 1\nline 2\n"),
            "multi_two_trailing": .string("line 1\nline 2\n\n"),
            "multi_leading_space": .string("  indented\nline 2\n"),
            "multi_blank_line": .string("para 1\n\npara 2\n"),
        ]
        let input: [String: JSONValue] = [
            "version": .integer(1),
            "dashboard": .string("quote-test"),
            "title": .string("Quote Test"),
            "z_extra": .object(edgeStrings),
            "a_extra": .array([.integer(1), .double(2.5), .bool(false), .null, .object([:]), .array([])]),
        ]

        let firstYAML = try DashboardYAMLCodec.emitYAML(from: input)
        let secondYAML = try DashboardYAMLCodec.emitYAML(from: input)
        #expect(firstYAML == secondYAML)
        #expect(firstYAML.hasSuffix("\n"))
        #expect(!firstYAML.contains("&"))
        #expect(!firstYAML.contains("!!"))

        let topLines = firstYAML.split(separator: "\n").filter { !$0.hasPrefix(" ") }
        #expect(
            topLines.map { String($0.prefix { $0 != ":" }) } == [
                "version", "dashboard", "title", "a_extra", "z_extra",
            ])

        let reparsed = try DashboardYAMLCodec.parseToJSONObject(firstYAML)
        #expect(reparsed == input)
    }

    @Test("Emitter fails closed on non-finite numbers without returning partial text")
    func emitterRejectsNonFiniteNumbers() throws {
        let invalid: [String: JSONValue] = [
            "version": .integer(1),
            "bad": .double(.infinity),
        ]
        do {
            _ = try DashboardYAMLCodec.emitYAML(from: invalid)
            Issue.record("Expected nonFiniteNumber error")
        } catch let error as DashboardYAMLParseError {
            #expect(error.primaryDiagnostic?.kind == .nonFiniteNumber)
        }
    }

    @Test("YAML parser diagnostics never echo sensitive pasted YAML content")
    func diagnosticsRedactSensitivePastedContent() throws {
        let secretToken = "SECRET_FILTER_CUSTOMER_SSN_987654321"
        let brokenPayloads = [
            "title: \"\(secretToken)\"\n\tbad: [unclosed",
            "title: \"\(secretToken)\"\nvalue: &anchor \(secretToken)\n",
            "title: \"\(secretToken)\"\ntitle: \"\(secretToken)\"\n",
            "title: \"\(secretToken)\"\n---\nother: \"\(secretToken)\"\n",
        ]
        for payload in brokenPayloads {
            do {
                _ = try DashboardYAMLCodec.parseToJSONObject(payload)
                Issue.record("Expected parse failure")
            } catch let error as DashboardYAMLParseError {
                #expect(!error.description.contains(secretToken))
                #expect(!error.debugDescription.contains(secretToken))
                #expect(!(error.errorDescription ?? "").contains(secretToken))
                for diagnostic in error.diagnostics {
                    #expect(!diagnostic.message.contains(secretToken))
                    #expect(!diagnostic.formattedDescription.contains(secretToken))
                    #expect(!diagnostic.debugDescription.contains(secretToken))
                }
            }
        }
    }
}
