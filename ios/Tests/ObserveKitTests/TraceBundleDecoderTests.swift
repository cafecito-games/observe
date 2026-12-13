// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveKit Direct TraceBundleDecoder & Lazy JSONValue Paths")
struct TraceBundleDecoderTests {
    @Test("Direct TraceBundleDecoder matches legacy OpenAPI DTO mapper on populated fixture")
    func directTraceBundleDecoderMatchesLegacyDTOPathOnFixture() throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "trace", variant: .populated)

        let fastBundle = try ObserveWireDecoder.decodeTraceBundle(from: fixtureData)
        let legacyDTO = try ObserveWireDecoder.makeJSONDecoder().decode(
            Components.Schemas.TraceBundle.self,
            from: fixtureData
        )
        let legacyBundle = try DomainMapper.mapTraceBundle(legacyDTO)

        #expect(fastBundle == legacyBundle)
        #expect(fastBundle.traceID == "4b249cf4dce705a954ec4af56d2cf106")
        #expect(fastBundle.transactions.count == 1)
        #expect(fastBundle.transactions[0].spans.count == 1)
        #expect(fastBundle.logs.count == 2)
        #expect(fastBundle.events.count == 1)
        #expect(fastBundle.events[0].attachments.count == 1)
        #expect(fastBundle.events[0].stackFrames.count == 5)
    }

    @Test("Direct TraceBundleDecoder preserves JSONValue types, 64-bit ints, bools, and unknown fields")
    func directTraceBundleDecoderPreservesJSONValueFidelityAndForwardCompatibility() throws {
        let largeInt: Int64 = Int64.max - 7
        let bundle = try TraceBundleDecoder.decode(from: Data(Self.fidelityTraceJSON(largeInt: largeInt).utf8))

        let transaction = try #require(bundle.transactions.first)
        #expect(transaction.payload["flag_true"] == .bool(true))
        #expect(transaction.payload["flag_false"] == .bool(false))
        #expect(transaction.payload["zero_int"] == .integer(0))
        #expect(transaction.payload["one_int"] == .integer(1))
        #expect(transaction.payload["neg_int"] == .integer(-99))
        #expect(transaction.payload["large_int"] == .integer(largeInt))
        #expect(transaction.payload["float_num"] == .double(3.25))
        #expect(transaction.payload["null_val"] == .null)
        #expect(
            transaction.payload["nested_arr"]
                == .array([
                    .bool(true), .bool(false), .integer(0), .integer(1), .string("text"),
                    .object(["k": .string("v")]),
                ])
        )

        let childSpan = try #require(transaction.spans.first)
        #expect(childSpan.attributes["rows"] == .integer(1))
        #expect(childSpan.attributes["cached"] == .bool(false))
        #expect(childSpan.attributes["hit"] == .bool(true))
        #expect(childSpan.attributes["cost"] == .double(0.75))

        let log = try #require(bundle.logs.first)
        #expect(log.body == "  leading and trailing spaces preserved  ")
        #expect(log.attributes["bool_true"] == .bool(true))
        #expect(log.attributes["bool_false"] == .bool(false))
        #expect(log.attributes["int_one"] == .integer(1))
        #expect(log.attributes["int_zero"] == .integer(0))
        #expect(log.attributes["ratio"] == .double(0.5))
        #expect(log.attributes["empty"] == .null)

        let event = try #require(bundle.events.first)
        #expect(event.payload["contexts"]?.objectValue?["trace"]?.objectValue?["span_id"] == .string("span-child"))
        #expect(event.attachments.first?.contentType == "application/octet-stream")
    }

    @Test("TraceBundleDecoder fails closed with decodingFailed on malformed or mistyped JSON")
    func directTraceBundleDecoderRejectsMalformedJSON() {
        for payload in Self.decodingFailurePayloads {
            do {
                _ = try TraceBundleDecoder.decode(from: Data(payload.utf8))
                Issue.record("Expected decodingFailed for \(payload)")
            } catch let error as ObserveError {
                guard case .decodingFailed = error else {
                    Issue.record("Expected .decodingFailed for \(payload), got \(error)")
                    continue
                }
            } catch {
                Issue.record("Unexpected error \(error) for \(payload)")
            }
        }
    }

    @Test("TraceBundleDecoder fails closed with exact MappingError field paths")
    func directTraceBundleDecoderReportsExactMappingErrorPaths() {
        MappingTestAssertions.expectMappingFailure(type: "TraceBundle", field: "trace_id") {
            try TraceBundleDecoder.decode(
                from: Data(#"{"trace_id":"   ","transactions":[],"logs":[],"events":[]}"#.utf8)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "TransactionRecord", field: "payload") {
            try TraceBundleDecoder.decode(from: Data(Self.nonObjectPayloadTraceJSON.utf8))
        }
        MappingTestAssertions.expectMappingFailure(type: "TraceSpan", field: "payload.spans[0].span_id") {
            try TraceBundleDecoder.decode(from: Data(Self.blankSpanIDTraceJSON.utf8))
        }
        MappingTestAssertions.expectMappingFailure(type: "TraceSpan", field: "payload.spans[0].timestamp") {
            try TraceBundleDecoder.decode(from: Data(Self.reversedSpanTimestampTraceJSON.utf8))
        }
    }

    @Test("JSONValue reports exact nested dotted and indexed paths lazily when mapping fails")
    func jsonValueLazyErrorPathFormatting() throws {
        let nestedObject = try OpenAPIValueContainer(
            unvalidatedValue: [
                "nested": [
                    "items": [
                        ["ok": 1],
                        ["bad": Double.infinity],
                    ]
                ]
            ]
        )

        do {
            _ = try JSONValue.mapOpenAPIValueObject(nestedObject, typeName: "TransactionRecord", field: "payload")
            Issue.record("Expected MappingError for non-finite nested double")
        } catch let error as MappingError {
            #expect(error.typeName == "TransactionRecord")
            #expect(error.field == "payload.nested.items[1].bad")
            #expect(error.reason == "must be a finite number")
        }

        let attributeMap: [String: OpenAPIValueContainer] = [
            "metrics": try OpenAPIValueContainer(unvalidatedValue: [["value": Double.nan]])
        ]
        do {
            _ = try JSONValue.mapOpenAPIValueDictionary(attributeMap, typeName: "LogRecord", field: "attributes")
            Issue.record("Expected MappingError for NaN nested attribute")
        } catch let error as MappingError {
            #expect(error.typeName == "LogRecord")
            #expect(error.field == "attributes.metrics[0].value")
            #expect(error.reason == "must be a finite number")
        }
    }

    @Test("TraceBundleDecoder validates known optional symbolication and truncation fields and error precedence")
    func directTraceBundleDecoderValidatesKnownOptionalsAndErrorPrecedence() throws {
        let validSymbolicated = Data(Self.validSymbolicatedTraceJSON.utf8)
        let fastBundle = try TraceBundleDecoder.decode(from: validSymbolicated)
        let legacyDTO = try ObserveWireDecoder.makeJSONDecoder().decode(
            Components.Schemas.TraceBundle.self,
            from: validSymbolicated
        )
        #expect(fastBundle == (try DomainMapper.mapTraceBundle(legacyDTO)))

        for malformed in Self.knownOptionalFailurePayloads {
            do {
                _ = try TraceBundleDecoder.decode(from: Data(malformed.utf8))
                Issue.record("Expected decodingFailed for \(malformed)")
            } catch let error as ObserveError {
                guard case .decodingFailed = error else {
                    Issue.record("Expected .decodingFailed for \(malformed), got \(error)")
                    continue
                }
            } catch {
                Issue.record("Unexpected error \(error) for \(malformed)")
            }
        }
    }

    @Test("JSONValue preserves NSNumber integers vs CFBoolean when bridged through OpenAPIValueContainer")
    func jsonValueDistinguishesNSNumberIntegerFromBool() throws {
        let container = try OpenAPIValueContainer(
            unvalidatedValue: [
                "int_one": NSNumber(value: 1),
                "int_zero": NSNumber(value: 0),
                "bool_true": NSNumber(value: true),
                "bool_false": NSNumber(value: false),
            ]
        )

        let mapped = try JSONValue.mapOpenAPIValueObject(container, typeName: "TransactionRecord", field: "payload")
        #expect(mapped["int_one"] == .integer(1))
        #expect(mapped["int_zero"] == .integer(0))
        #expect(mapped["bool_true"] == .bool(true))
        #expect(mapped["bool_false"] == .bool(false))
    }
}

extension TraceBundleDecoderTests {
    private static let decodingFailurePayloads: [String] = [
        "",
        "not-json",
        "[]",
        #"{"trace_id":"t1","transactions":[],"logs":[]}"#,
        #"{"trace_id":"t1","transactions":"bad","logs":[],"events":[]}"#,
        """
        {"trace_id":"t1","transactions":[{"event_id":"e","trace_id":"t1","span_id":"s",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","name":"n",\
        "duration_ms":true,"span_count":0}],"logs":[],"events":[]}
        """,
        """
        {"trace_id":"t1","transactions":[{"event_id":"e","trace_id":"t1","span_id":"s",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","name":"n",\
        "duration_ms":1,"span_count":true}],"logs":[],"events":[]}
        """,
        """
        {"trace_id":"t1","transactions":[{"event_id":"e","trace_id":"t1","span_id":"s",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","name":"n",\
        "duration_ms":1,"span_count":1.5}],"logs":[],"events":[]}
        """,
        """
        {"trace_id":"t1","transactions":[],"logs":[{"timestamp":"2026-12-08T00:00:00Z",\
        "project_id":"1","level":"info","severity":9,"body":"hi","attributes":["not-obj"]}],"events":[]}
        """,
    ]

    private static let knownOptionalFailurePayloads: [String] = [
        #"{"trace_id":"t1","logs_truncated":"yes","transactions":[],"logs":[],"events":[]}"#,
        #"{"trace_id":"t1","logs_truncated":1,"transactions":[],"logs":[],"events":[]}"#,
        #"{"trace_id":"","transactions":[],"logs":[]}"#,
        """
        {"trace_id":"t1","transactions":[{"event_id":"e","trace_id":"t1","span_id":"s",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","name":"n","duration_ms":-5,\
        "span_count":0}],"logs":[],"events":[{"event_id":"ev1","group_id":"g1",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","level":"error","title":"boom",\
        "resolved_exceptions":"invalid"}]}
        """,
        """
        {"trace_id":"t1","transactions":[],"logs":[],"events":[{"event_id":"ev1","group_id":"g1",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","level":"error","title":"boom",\
        "resolved_exceptions":"invalid"}]}
        """,
        """
        {"trace_id":"t1","transactions":[],"logs":[],"events":[{"event_id":"ev1","group_id":"g1",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","level":"error","title":"boom",\
        "resolved_threads":[{"crashed":"not-bool"}]}]}
        """,
        """
        {"trace_id":"t1","transactions":[],"logs":[],"events":[{"event_id":"ev1","group_id":"g1",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","level":"error","title":"boom",\
        "resolved_exceptions":[{"frames":[{"lineno":"not-int"}]}]}]}
        """,
        """
        {"trace_id":"t1","transactions":[],"logs":[],"events":[{"event_id":"ev1","group_id":"g1",\
        "timestamp":"2026-12-08T00:00:00Z","project_id":"1","level":"error","title":"boom",\
        "symbolication_status":"unknown_status"}]}
        """,
    ]

    private static let validSymbolicatedTraceJSON = """
        {
          "trace_id": "t-sym", "logs_truncated": true, "transactions": [], "logs": [],
          "events": [{
            "event_id": "ev-sym", "group_id": "grp-sym", "timestamp": "2026-12-08T00:00:00Z",
            "project_id": "1", "level": "error", "title": "Native crash",
            "symbolication_status": "symbolicated",
            "resolved_exceptions": [{
              "type": "SIGSEGV", "value": "bad address", "future_exc_field": 1,
              "frames": [{"function": "Tick", "lineno": 42, "in_app": true, "resolved": true,
                "instruction_addr": 4096, "future_frame_field": "ok"}]
            }],
            "resolved_threads": [{"id": "1", "name": "main", "crashed": true, "current": true, "frames": []}]
          }]
        }
        """

    private static let nonObjectPayloadTraceJSON = """
        {
          "trace_id": "t1",
          "transactions": [{
            "event_id": "e", "trace_id": "t1", "span_id": "s",
            "timestamp": "2026-12-08T00:00:00Z", "project_id": "1", "name": "n",
            "duration_ms": 1, "span_count": 0, "payload": ["not-an-object"]
          }],
          "logs": [],
          "events": []
        }
        """

    private static let blankSpanIDTraceJSON = """
        {
          "trace_id": "t1",
          "transactions": [{
            "event_id": "e", "trace_id": "t1", "span_id": "s",
            "timestamp": "2026-12-08T00:00:00Z", "project_id": "1", "name": "n",
            "duration_ms": 1, "span_count": 1,
            "payload": {"spans": [{"span_id": "", "start_timestamp": "2026-12-08T00:00:00Z"}]}
          }],
          "logs": [],
          "events": []
        }
        """

    private static let reversedSpanTimestampTraceJSON = """
        {
          "trace_id": "t1",
          "transactions": [{
            "event_id": "e", "trace_id": "t1", "span_id": "s",
            "timestamp": "2026-12-08T00:00:01Z", "project_id": "1", "name": "n",
            "duration_ms": 1, "span_count": 1,
            "payload": {
              "spans": [{
                "span_id": "c1",
                "start_timestamp": "2026-12-08T00:00:02Z",
                "timestamp": "2026-12-08T00:00:01Z"
              }]
            }
          }],
          "logs": [],
          "events": []
        }
        """

    private static func fidelityTraceJSON(largeInt: Int64) -> String {
        fidelityTraceJSONTemplate.replacingOccurrences(of: "__LARGE_INT__", with: String(largeInt))
    }

    private static let fidelityTraceJSONTemplate = """
        {
          "trace_id": "trace-fidelity", "future_bundle_field": {"nested": [1, true]},
          "transactions": [{
            "event_id": "tx-1", "trace_id": "trace-fidelity", "span_id": "span-root",
            "timestamp": "2026-12-08T15:25:14.500Z", "project_id": "1", "name": "GET /items",
            "op": "http.server", "status": "ok", "duration_ms": 42.5, "service": "api",
            "span_count": 1, "tags": {"region": "us-east"}, "future_tx_field": "ignored",
            "payload": {
              "start_timestamp": "2026-12-08T15:25:14.4575Z",
              "flag_true": true, "flag_false": false, "zero_int": 0, "one_int": 1, "neg_int": -99,
              "large_int": __LARGE_INT__, "float_num": 3.25, "null_val": null,
              "nested_arr": [true, false, 0, 1, "text", {"k": "v"}],
              "spans": [{
                "span_id": "span-child", "parent_span_id": "span-root", "op": "db.query",
                "start_timestamp": 1765207514.46, "timestamp": 1765207514.49,
                "data": {"rows": 1, "cached": false, "hit": true, "cost": 0.75}
              }]
            }
          }],
          "logs": [{
            "id": 99, "timestamp": "2026-12-08T15:25:14.470Z", "project_id": "1",
            "level": "info", "severity": 9, "body": "  leading and trailing spaces preserved  ",
            "future_log_field": 123,
            "attributes": {
              "bool_true": true, "bool_false": false, "int_one": 1, "int_zero": 0,
              "ratio": 0.5, "empty": null
            }
          }],
          "events": [{
            "event_id": "evt-1", "group_id": "grp-1", "timestamp": "2026-12-08T15:25:14.480Z",
            "project_id": "1", "level": "error", "title": "Failure", "future_event_field": true,
            "payload": {"contexts": {"trace": {"span_id": "span-child"}}},
            "attachments": [{
              "id": 5, "event_id": "evt-1", "project_id": "1",
              "timestamp": "2026-12-08T15:25:14.485Z", "filename": "dump.bin",
              "size_bytes": 16, "sha256": "abc123", "future_att_field": "ok"
            }]
          }]
        }
        """
}
