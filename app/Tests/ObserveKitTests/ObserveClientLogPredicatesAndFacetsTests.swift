// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveKit Log Predicates, Shared Encoding, and Facets")
struct ObserveClientLogPredicatesAndFacetsTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    @Test("Legacy exact LogQuery normalizes into canonical equality predicates and escapes wildcards")
    func legacyExactLogQueryNormalizesToCanonicalPredicates() {
        let legacy = LogQuery(
            project: "game",
            timeRange: .last15Minutes,
            search: "timeout",
            levels: [.error],
            service: "uzir-*",
            serverID: "node-1",
            environment: "prod?1",
            release: #"v1\2"#,
            traceID: "trace-abc",
            attributes: [
                "region": "eu",
                "url": "https://x?a=b*1",
            ]
        )
        let canonical = LogQuery(
            project: "game",
            timeRange: .last15Minutes,
            search: "timeout",
            levels: [.error],
            predicates: [
                .equals(.attribute("url"), "https://x?a=b*1"),
                .equals(.promoted(.release), #"v1\2"#),
                .equals(.promoted(.service), "uzir-*"),
                .equals(.promoted(.environment), "prod?1"),
                .equals(.promoted(.serverID), "node-1"),
                .equals(.promoted(.traceID), "trace-abc"),
                .equals(.attribute("region"), "eu"),
            ]
        )

        #expect(legacy == canonical)
        #expect(legacy.service == "uzir-*")
        #expect(legacy.environment == "prod?1")
        #expect(legacy.attributes == ["region": "eu", "url": "https://x?a=b*1"])

        let encoded = LogQueryEncoder.encode(legacy, now: Self.fixedNow)
        #expect(encoded.service == #"uzir-\*"#)
        #expect(encoded.environment == #"prod\?1"#)
        #expect(encoded.release == #"v1\\2"#)
        #expect(encoded.attributes == ["region=eu", #"url=https://x\?a=b\*1"#])
    }

    @Test("Generated queryLogs, queryLogFacets, and SSE LogTailQueryEncoder share byte-for-byte predicate encoding")
    func generatedHistoryFacetsAndTailEncodeIdenticalPredicates() async throws {
        let query = Self.makeMixedPredicateQuery()
        let emptyFacetsJSON =
            #"{"from":"2026-12-08T15:10:14Z","to":"2026-12-08T15:25:14Z","#
            + #""matching_logs":0,"fields":[],"fields_truncated":false}"#
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "tailLogs" {
                var headers = HTTPFields()
                headers[.contentType] = "text/event-stream"
                return (HTTPResponse(status: .ok, headerFields: headers), HTTPBody(Data(": connected\n\n".utf8)))
            }
            if operationID == "queryLogFacets" {
                return jsonResponse(status: 200, json: emptyFacetsJSON)
            }
            return jsonResponse(status: 200, json: #"{"logs":[],"has_more":false}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        _ = try await client.fetchLogs(query, now: Self.fixedNow)
        _ = try await client.fetchLogFacets(
            LogFacetQuery(logQuery: query, fieldLimit: 25, valueLimit: 10),
            now: Self.fixedNow
        )
        for try await _ in client.tailLogs(query, now: Self.fixedNow) {}

        #expect(transport.recordedRequests.count == 3)
        let historyItems = try queryItems(from: try #require(transport.recordedRequests[0].request.path))
        let facetsItems = try queryItems(from: try #require(transport.recordedRequests[1].request.path))
        let tailItems = try queryItems(from: try #require(transport.recordedRequests[2].request.path))

        assertCanonicalPredicateParity(across: [historyItems, facetsItems, tailItems])
        #expect(facetsItems.first(where: { $0.name == "field_limit" })?.value == "25")
        #expect(facetsItems.first(where: { $0.name == "value_limit" })?.value == "10")
        #expect(tailItems.first(where: { $0.name == "to" }) == nil)
        #expect(historyItems.first(where: { $0.name == "to" }) != nil)
        #expect(facetsItems.first(where: { $0.name == "to" }) != nil)
    }

    @Test("Invalid glob escapes, overlong values, and wildcard overflow fail closed before hitting transport")
    func malformedPredicatesFailClosedLocally() async {
        let invalidPredicates: [LogPredicate] = [
            .matches(.promoted(.service), #"uzir-\"#),
            .matches(.promoted(.service), #"uzir-\a"#),
            .matches(.promoted(.service), String(repeating: "*", count: LogGlob.maxWildcardCount + 1)),
            .equals(.promoted(.service), ""),
            .equals(.attribute("bad=key"), "value"),
            .equals(.attribute(" leading"), "value"),
            .equals(.promoted(.service), String(repeating: "*", count: 200)),
        ]

        let transport = StubClientTransport { _, _, _ in
            Issue.record("Transport must not be called for invalid predicates")
            return jsonResponse(status: 200, json: #"{"logs":[],"has_more":false}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        for predicate in invalidPredicates {
            #expect(predicate.validationError() != nil)
            let query = LogQuery(predicates: [predicate])
            await assertRejectedBeforeTransport(query: query, client: client)
        }

        // Duplicate explicit predicates and legacy-vs-explicit conflicts must fail closed instead of collapsing.
        let duplicateExplicit = LogQuery(predicates: [
            .equals(.promoted(.service), "api"),
            .isNot(.promoted(.service), "staging"),
        ])
        #expect(duplicateExplicit.predicates.count == 2)
        await assertRejectedBeforeTransport(query: duplicateExplicit, client: client)

        let legacyConflict = LogQuery(
            service: "api",
            predicates: [.isNot(.promoted(.service), "staging")]
        )
        #expect(legacyConflict.predicates.count == 2)
        await assertRejectedBeforeTransport(query: legacyConflict, client: client)

        #expect(transport.recordedRequests.isEmpty)
    }

    private func assertRejectedBeforeTransport(query: LogQuery, client: ObserveClient) async {
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchLogs(query, now: Self.fixedNow)
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchLogFacets(LogFacetQuery(logQuery: query), now: Self.fixedNow)
        }
        do {
            for try await _ in client.tailLogs(query, now: Self.fixedNow) {}
            Issue.record("Expected tailLogs to fail closed for \(query)")
        } catch let error as ObserveError {
            if case .badRequest = error {
                // Expected fail-closed validation rejection
            } else {
                Issue.record("Expected .badRequest, got \(error)")
            }
        } catch {
            Issue.record("Unexpected error: \(error)")
        }
    }

    @Test("Facet response mapping rejects unknown field kinds, unrecognized promoted fields, and invalid counts")
    func facetDecodingFailsClosedOnMalformedResponses() {
        let baseHeader =
            #"{"from":"2026-12-08T15:00:00Z","to":"2026-12-08T16:00:00Z","matching_logs":1,"fields":["#
        let baseFooter = #"],"fields_truncated":false}"#
        let unknownKind =
            baseHeader
            + #"{"key":"service","kind":"derived","matching_logs":1,"values":[],"values_truncated":false}"#
            + baseFooter
        let unknownPromoted =
            baseHeader
            + #"{"key":"host_ip","kind":"promoted","matching_logs":1,"values":[],"values_truncated":false}"#
            + baseFooter
        let negativeCount =
            baseHeader
            + #"{"key":"service","kind":"promoted","matching_logs":1,"#
            + #""values":[{"value":"api","count":-1}],"values_truncated":false}"#
            + baseFooter
        let reversedWindow =
            #"{"from":"2026-12-08T16:00:00Z","to":"2026-12-08T15:00:00Z","#
            + #""matching_logs":0,"fields":[],"fields_truncated":false}"#
        let duplicateField =
            baseHeader
            + #"{"key":"service","kind":"promoted","matching_logs":1,"values":[],"values_truncated":false},"#
            + #"{"key":"service","kind":"promoted","matching_logs":1,"values":[],"values_truncated":false}"#
            + baseFooter

        for json in [unknownKind, unknownPromoted, negativeCount, reversedWindow, duplicateField, "{not-json"] {
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeLogFacets(from: Data(json.utf8))
            }
        }
    }

    @Test("LiveLogService caches fetchLogFacets and clears facet cache on invalidateCache")
    func liveLogServiceCachesAndInvalidatesFacets() async throws {
        let facetsJSON =
            #"{"from":"2026-12-08T15:10:14Z","to":"2026-12-08T15:25:14Z","matching_logs":4,"fields":["#
            + #"{"key":"service","kind":"promoted","matching_logs":4,"#
            + #""values":[{"value":"uzir-api","count":4}],"values_truncated":false}],"fields_truncated":false}"#
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: facetsJSON)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveLogService(
            client: client,
            logsTTL: 30,
            logFacetsTTL: 30,
            now: { Self.fixedNow }
        )

        let query = LogFacetQuery(timeRange: .last15Minutes)
        let first = try await service.fetchLogFacets(query)
        let second = try await service.fetchLogFacets(query)
        #expect(first == second)
        #expect(transport.recordedRequests.count == 1)

        await service.invalidateCache()
        _ = try await service.fetchLogFacets(query)
        #expect(transport.recordedRequests.count == 2)
    }

    private static func makeMixedPredicateQuery() -> LogQuery {
        LogQuery(
            project: "game-server",
            timeRange: .last15Minutes,
            search: "disconnect",
            levels: [.error, .warn],
            predicates: [
                .matches(.promoted(.service), "uzir-*"),
                .equals(.promoted(.environment), "prod*1"),
                .isNot(.promoted(.release), "v1.0?beta"),
                .exists(.promoted(.serverID)),
                .matches(.attribute("zone"), "eu-?"),
                .equals(.attribute("path"), #"/a\b*c"#),
                .isNot(.attribute("region"), "us-east"),
                .exists(.attribute("duration_ms")),
            ],
            limit: 50
        )
    }

    private func assertCanonicalPredicateParity(across itemGroups: [[URLQueryItem]]) {
        for items in itemGroups {
            #expect(items.first(where: { $0.name == "service" })?.value == "uzir-*")
            #expect(items.first(where: { $0.name == "env" })?.value == #"prod\*1"#)
            #expect(items.first(where: { $0.name == "environment" }) == nil)
            #expect(items.filter { $0.name == "attr" }.map(\.value) == [#"path=/a\\b\*c"#, "zone=eu-?"])
            #expect(
                items.filter { $0.name == "not" }.map(\.value) == [
                    #"release=v1.0\?beta"#,
                    "attr.region=us-east",
                ]
            )
            #expect(
                items.filter { $0.name == "exists" }.map(\.value) == [
                    "server_id",
                    "attr.duration_ms",
                ]
            )
        }
    }

    private func queryItems(from path: String) throws -> [URLQueryItem] {
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        return components.queryItems ?? []
    }
}
