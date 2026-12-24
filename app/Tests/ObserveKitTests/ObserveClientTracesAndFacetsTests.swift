// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveKit Trace Summary Encoding & Mapping")
struct ObserveClientTracesAndFacetsTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    @Test("TraceSummaryFilter normalizes order for identical Hashable keys and wire parity")
    func canonicalEncodingAndParityAcrossTracesAndFacets() async throws {
        let filterA = makeSampleFilter(
            services: ["stripe", "checkout-api", "stripe"],
            operations: ["http.server", "db.query"],
            tags: [
                TraceTagPredicate(key: "tier", value: "vip"),
                TraceTagPredicate(key: "region", value: "eu=west"),
            ]
        )
        let filterB = makeSampleFilter(
            services: ["checkout-api", "stripe"],
            operations: ["db.query", "http.server"],
            tags: [
                TraceTagPredicate(key: "region", value: "eu=west"),
                TraceTagPredicate(key: "tier", value: "vip"),
            ]
        )
        #expect(filterA == filterB)
        #expect(filterA.hashValue == filterB.hashValue)

        let transport = StubClientTransport { _, _, operationID in
            if operationID == "queryTraceFacets" {
                return jsonResponse(status: 200, json: Self.emptyFacetsJSON)
            }
            return jsonResponse(status: 200, json: #"{"traces":[],"has_more":false}"#)
        }
        let client = makeClient(transport: transport)

        _ = try await client.fetchTraces(
            TraceSummaryQuery(filter: filterA, limit: 25, cursor: "opaque_cursor_v1"),
            now: Self.fixedNow
        )
        _ = try await client.fetchTraceFacets(
            TraceFacetQuery(filter: filterB, fieldLimit: 30, valueLimit: 15),
            now: Self.fixedNow
        )

        #expect(transport.recordedRequests.count == 2)
        let traceItems = try queryItems(from: try #require(transport.recordedRequests[0].request.path))
        let facetItems = try queryItems(from: try #require(transport.recordedRequests[1].request.path))
        assertCanonicalFilterParity(across: [traceItems, facetItems])
        #expect(traceItems.first(where: { $0.name == "limit" })?.value == "25")
        #expect(traceItems.first(where: { $0.name == "cursor" })?.value == "opaque_cursor_v1")
        #expect(facetItems.first(where: { $0.name == "field_limit" })?.value == "30")
        #expect(facetItems.first(where: { $0.name == "value_limit" })?.value == "15")
    }

    @Test("Invalid filters, durations, tags, limits, and cursors fail closed before transport")
    func invalidQueriesRejectedBeforeTransport() async {
        let transport = StubClientTransport { _, _, _ in
            Issue.record("Transport must not be called for invalid queries")
            return jsonResponse(status: 200, json: #"{"traces":[],"has_more":false}"#)
        }
        let client = makeClient(transport: transport)

        for filter in Self.invalidFilters {
            #expect(TraceQueryEncoder.validate(filter) != nil)
            await #expect(throws: ObserveError.self) {
                _ = try await client.fetchTraces(TraceSummaryQuery(filter: filter), now: Self.fixedNow)
            }
            await #expect(throws: ObserveError.self) {
                _ = try await client.fetchTraceFacets(TraceFacetQuery(filter: filter), now: Self.fixedNow)
            }
        }

        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraces(TraceSummaryQuery(limit: 201), now: Self.fixedNow)
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraces(TraceSummaryQuery(cursor: "   "), now: Self.fixedNow)
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraceFacets(TraceFacetQuery(fieldLimit: 101), now: Self.fixedNow)
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraceFacets(TraceFacetQuery(valueLimit: -1), now: Self.fixedNow)
        }

        #expect(transport.recordedRequests.isEmpty)
    }

    @Test("TracePage decoding fails closed on malformed summaries, duplicates, and missing cursor")
    func malformedTracePagesFailClosed() {
        let validRow = Self.summaryJSON(id: "t1", name: "a")
        let malformedPages: [String] = [
            #"{"traces":[],"has_more":true}"#,
            #"{"traces":[],"has_more":true,"next_cursor":"   "}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "", name: "a"))],"has_more":false}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "t1", name: " "))],"has_more":false}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "t1", name: "a", reversedTime: true))],"has_more":false}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "t1", name: "a", durationMs: -1))],"has_more":false}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "t1", name: "a", services: #"[""]"#))],"has_more":false}"#,
            #"{"traces":[\#(Self.summaryJSON(id: "t1", name: "a", spanCount: -1))],"has_more":false}"#,
            #"{"traces":[\#(validRow),\#(validRow)],"has_more":false}"#,
        ]

        for json in malformedPages {
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeTracePage(from: Data(json.utf8))
            }
        }
    }

    @Test("TraceFacetsResponse decoding fails closed on invalid fields, counts, and windows")
    func malformedTraceFacetsFailClosed() {
        let baseHeader =
            #"{"from":"2026-12-10T03:00:00Z","to":"2026-12-10T04:00:00Z","matching_traces":1,"fields":["#
        let baseFooter = #"],"fields_truncated":false}"#
        let promotedService =
            #"{"key":"service","kind":"promoted","matching_traces":1,"values":[],"values_truncated":false}"#

        let malformedFacets: [String] = [
            #"{"from":"2026-12-10T04:00:00Z","to":"2026-12-10T03:00:00Z","#
                + #""matching_traces":0,"fields":[],"fields_truncated":false}"#,
            #"{"from":"2026-12-10T03:00:00Z","to":"2026-12-10T04:00:00Z","#
                + #""matching_traces":-1,"fields":[],"fields_truncated":false}"#,
            baseHeader
                + #"{"key":"unknown","kind":"promoted","matching_traces":1,"values":[],"values_truncated":false}"#
                + baseFooter,
            baseHeader
                + #"{"key":"service","kind":"promoted","matching_traces":1,"#
                + #""values":[{"value":"api","count":-1}],"values_truncated":false}"#
                + baseFooter,
            baseHeader
                + #"{"key":"service","kind":"promoted","matching_traces":1,"#
                + #""values":[{"value":"","count":1}],"values_truncated":false}"#
                + baseFooter,
            baseHeader + promotedService + "," + promotedService + baseFooter,
        ]

        for json in malformedFacets {
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeTraceFacets(from: Data(json.utf8))
            }
        }
    }

    private func makeSampleFilter(
        services: [String],
        operations: [String],
        tags: [TraceTagPredicate]
    ) -> TraceSummaryFilter {
        TraceSummaryFilter(
            project: "game",
            timeRange: .last15Minutes,
            queryText: "  POST /checkout  ",
            services: services,
            environment: "production",
            release: "2026.12.10",
            operations: operations,
            serverID: "node-1",
            errorsOnly: true,
            minimumDurationMilliseconds: 250,
            maximumDurationMilliseconds: 2_500,
            tags: tags
        )
    }

    private func assertCanonicalFilterParity(across itemGroups: [[URLQueryItem]]) {
        for items in itemGroups {
            #expect(items.first(where: { $0.name == "project" })?.value == "game")
            #expect(items.first(where: { $0.name == "q" })?.value == "POST /checkout")
            #expect(items.filter { $0.name == "service" }.map(\.value) == ["checkout-api", "stripe"])
            #expect(items.first(where: { $0.name == "env" })?.value == "production")
            #expect(items.first(where: { $0.name == "environment" }) == nil)
            #expect(items.first(where: { $0.name == "release" })?.value == "2026.12.10")
            #expect(items.filter { $0.name == "op" }.map(\.value) == ["db.query", "http.server"])
            #expect(items.first(where: { $0.name == "server_id" })?.value == "node-1")
            #expect(items.first(where: { $0.name == "errors_only" })?.value == "true")
            #expect(items.first(where: { $0.name == "min_ms" })?.value.flatMap(Double.init) == 250)
            #expect(items.first(where: { $0.name == "max_ms" })?.value.flatMap(Double.init) == 2_500)
            #expect(items.filter { $0.name == "tag" }.map(\.value) == ["region=eu=west", "tier=vip"])
        }
    }

    private func makeClient(transport: any ClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )
    }

    private func queryItems(from path: String) throws -> [URLQueryItem] {
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        return components.queryItems ?? []
    }

    private static let emptyFacetsJSON =
        #"{"from":"2026-12-08T15:10:14Z","to":"2026-12-08T15:25:14Z","#
        + #""matching_traces":0,"fields":[],"fields_truncated":false}"#

    private static let invalidFilters: [TraceSummaryFilter] = [
        TraceSummaryFilter(services: ["   "]),
        TraceSummaryFilter(operations: [""]),
        TraceSummaryFilter(minimumDurationMilliseconds: -1),
        TraceSummaryFilter(maximumDurationMilliseconds: -5),
        TraceSummaryFilter(minimumDurationMilliseconds: .nan),
        TraceSummaryFilter(maximumDurationMilliseconds: .infinity),
        TraceSummaryFilter(minimumDurationMilliseconds: 500, maximumDurationMilliseconds: 100),
        TraceSummaryFilter(tags: [TraceTagPredicate(key: "", value: "eu")]),
        TraceSummaryFilter(tags: [TraceTagPredicate(key: "region", value: "   ")]),
        TraceSummaryFilter(tags: [TraceTagPredicate(key: "bad=key", value: "eu")]),
        TraceSummaryFilter(tags: [
            TraceTagPredicate(key: "region", value: "eu"),
            TraceTagPredicate(key: "region", value: "us"),
        ]),
    ]

    private static func summaryJSON(
        id: String,
        name: String,
        reversedTime: Bool = false,
        durationMs: Double = 10,
        services: String = #"["api"]"#,
        spanCount: Int = 1
    ) -> String {
        let started = reversedTime ? "2026-12-10T03:00:02Z" : "2026-12-10T03:00:00Z"
        let last = "2026-12-10T03:00:01Z"
        return #"{"trace_id":"\#(id)","name":"\#(name)","started_at":"\#(started)","#
            + #""last_activity_at":"\#(last)","duration_ms":\#(durationMs),"services":\#(services),"#
            + #""span_count":\#(spanCount),"transaction_count":1,"error_count":0}"#
    }
}
