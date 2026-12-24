// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

internal struct TraceCoverageJSONSpec {
    var partial: Bool
    var reason: String?
    var requestedFrom = "2026-12-14T10:00:00Z"
    var requestedTo = "2026-12-14T11:00:00Z"
    var effectiveFrom = "2026-12-14T10:00:00Z"
    var effectiveTo = "2026-12-14T11:00:00Z"
    var candidatesExamined: Int64 = 100
    var candidateLimit: Int64 = 100

    func render() -> String {
        var parts = [
            #""partial":\#(partial ? "true" : "false")"#,
            #""requested_from":"\#(requestedFrom)""#,
            #""requested_to":"\#(requestedTo)""#,
            #""effective_from":"\#(effectiveFrom)""#,
            #""effective_to":"\#(effectiveTo)""#,
            #""candidates_examined":\#(candidatesExamined)"#,
            #""candidate_limit":\#(candidateLimit)"#,
        ]
        if let reason {
            parts.append(#""reason":"\#(reason)""#)
        }
        return "{\(parts.joined(separator: ","))}"
    }
}

internal enum TraceCoverageTestFixtures {
    static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    static let legacyFacetsJSON =
        #"{"from":"2026-12-14T10:00:00Z","to":"2026-12-14T11:00:00Z","#
        + #""matching_traces":0,"fields":[],"fields_truncated":false}"#

    static func makeClient(transport: StubClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
    }

    static func queryItems(from path: String) throws -> [URLQueryItem] {
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        return components.queryItems ?? []
    }

    static func pageJSON(
        hasMore: Bool,
        nextCursor: String? = nil,
        coverage: String? = nil
    ) -> String {
        var parts = [
            #""traces":[]"#,
            #""has_more":\#(hasMore ? "true" : "false")"#,
        ]
        if let nextCursor {
            parts.append(#""next_cursor":"\#(nextCursor)""#)
        }
        if let coverage {
            parts.append(#""coverage":\#(coverage)"#)
        }
        return "{\(parts.joined(separator: ","))}"
    }

    static func facetsJSON(coverage: String?, fieldsTruncated: Bool = false) -> String {
        var parts = [
            #""from":"2026-12-14T10:00:00Z""#,
            #""to":"2026-12-14T11:00:00Z""#,
            #""matching_traces":0"#,
            #""fields":[]"#,
            #""fields_truncated":\#(fieldsTruncated ? "true" : "false")"#,
        ]
        if let coverage {
            parts.append(#""coverage":\#(coverage)"#)
        }
        return "{\(parts.joined(separator: ","))}"
    }
}

@Suite("ObserveKit Trace Query Coverage Contract & Cache Isolation")
struct TraceCoverageTests {
    @Test("Public trace queries default to strict mode and opt into allow_partial on the wire")
    func strictDefaultAndOptInWireEncoding() async throws {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "queryTraceFacets" {
                return jsonResponse(status: 200, json: TraceCoverageTestFixtures.legacyFacetsJSON)
            }
            return jsonResponse(status: 200, json: #"{"traces":[],"has_more":false}"#)
        }
        let client = TraceCoverageTestFixtures.makeClient(transport: transport)

        let strictSummary = TraceSummaryQuery(limit: 25)
        let partialSummary = TraceSummaryQuery(limit: 25, allowPartial: true)
        #expect(strictSummary.allowPartial == false)
        #expect(partialSummary.allowPartial == true)
        #expect(strictSummary.withCursor("c1").allowPartial == false)
        #expect(partialSummary.withCursor("c2").allowPartial == true)
        #expect(strictSummary != partialSummary)

        let strictFacets = TraceFacetQuery(fieldLimit: 20)
        let partialFacets = TraceFacetQuery(fieldLimit: 20, allowPartial: true)
        #expect(strictFacets.allowPartial == false)
        #expect(partialFacets.allowPartial == true)
        #expect(strictFacets != partialFacets)

        _ = try await client.fetchTraces(strictSummary, now: TraceCoverageTestFixtures.fixedNow)
        _ = try await client.fetchTraces(partialSummary.withCursor("cur-v2"), now: TraceCoverageTestFixtures.fixedNow)
        _ = try await client.fetchTraceFacets(strictFacets, now: TraceCoverageTestFixtures.fixedNow)
        _ = try await client.fetchTraceFacets(partialFacets, now: TraceCoverageTestFixtures.fixedNow)

        let strictTraceItems = try TraceCoverageTestFixtures.queryItems(
            from: try #require(transport.recordedRequests[0].request.path)
        )
        let partialTraceItems = try TraceCoverageTestFixtures.queryItems(
            from: try #require(transport.recordedRequests[1].request.path)
        )
        let strictFacetItems = try TraceCoverageTestFixtures.queryItems(
            from: try #require(transport.recordedRequests[2].request.path)
        )
        let partialFacetItems = try TraceCoverageTestFixtures.queryItems(
            from: try #require(transport.recordedRequests[3].request.path)
        )

        #expect(strictTraceItems.first(where: { $0.name == "allow_partial" }) == nil)
        #expect(partialTraceItems.first(where: { $0.name == "allow_partial" })?.value == "true")
        #expect(partialTraceItems.first(where: { $0.name == "cursor" })?.value == "cur-v2")
        #expect(strictFacetItems.first(where: { $0.name == "allow_partial" }) == nil)
        #expect(partialFacetItems.first(where: { $0.name == "allow_partial" })?.value == "true")
    }

    @Test("Legacy 200 without coverage decodes with nil coverage and never fabricates bounds")
    func legacyResponsesLeaveCoverageUnknown() async throws {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "queryTraceFacets" {
                return jsonResponse(status: 200, json: TraceCoverageTestFixtures.legacyFacetsJSON)
            }
            return jsonResponse(status: 200, json: #"{"traces":[],"has_more":false}"#)
        }
        let client = TraceCoverageTestFixtures.makeClient(transport: transport)

        let page = try await client.fetchTraces(
            TraceSummaryQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        )
        let facets = try await client.fetchTraceFacets(
            TraceFacetQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        )

        #expect(page.coverage == nil)
        #expect(facets.coverage == nil)
    }

    @Test("Subsecond nanosecond cuts are preserved for partial acceptance and upper-bound rejection")
    func subsecondNanosecondPrecisionIsPreserved() async throws {
        let partialCut = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            requestedFrom: "2026-12-14T10:00:00.000000000Z",
            requestedTo: "2026-12-14T11:00:00.000000000Z",
            effectiveFrom: "2026-12-14T10:00:00.000000001Z",
            effectiveTo: "2026-12-14T11:00:00.000000000Z",
            candidatesExamined: 10_000,
            candidateLimit: 10_000
        ).render()
        let transport = StubClientTransport { _, _, operationID in
            let body =
                operationID == "queryTraceFacets"
                ? TraceCoverageTestFixtures.facetsJSON(coverage: partialCut)
                : TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: partialCut)
            return jsonResponse(status: 200, json: body)
        }
        let client = TraceCoverageTestFixtures.makeClient(transport: transport)
        let page = try await client.fetchTraces(
            TraceSummaryQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        )
        let facets = try await client.fetchTraceFacets(
            TraceFacetQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        )
        let pageCoverage = try #require(page.coverage)
        #expect(pageCoverage == facets.coverage)
        #expect(pageCoverage.isPartial && pageCoverage.reason == .materializedTraceLimit)
        #expect(pageCoverage.effectiveFromTimestamp.nanoseconds == 1)
        #expect(pageCoverage.effectiveFromTimestamp > pageCoverage.requestedFromTimestamp)
        #expect(pageCoverage.effectiveToTimestamp == pageCoverage.requestedToTimestamp)

        let shiftedUpper = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            requestedFrom: "2026-12-14T10:00:00.000000000Z",
            requestedTo: "2026-12-14T11:00:00.000000000Z",
            effectiveFrom: "2026-12-14T10:30:00.000000000Z",
            effectiveTo: "2026-12-14T10:59:59.999999999Z"
        ).render()
        #expect(throws: ObserveError.self) {
            _ = try ObserveWireDecoder.decodeTracePage(
                from: Data(TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: shiftedUpper).utf8)
            )
        }
        #expect(throws: ObserveError.self) {
            _ = try ObserveWireDecoder.decodeTraceFacets(
                from: Data(TraceCoverageTestFixtures.facetsJSON(coverage: shiftedUpper).utf8)
            )
        }
    }

    @Test("LiveTraceService never reuses partial cache entries for strict trace or facet requests")
    func cacheSeparatesPartialAndStrictQueries() async throws {
        let partialJSON = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            effectiveFrom: "2026-12-14T10:30:00Z"
        ).render()

        let transport = StubClientTransport { request, _, operationID in
            let items = try? TraceCoverageTestFixtures.queryItems(from: request.path ?? "")
            let isPartial = items?.first(where: { $0.name == "allow_partial" })?.value == "true"
            if operationID == "queryTraceFacets" {
                let body =
                    isPartial
                    ? TraceCoverageTestFixtures.facetsJSON(coverage: partialJSON)
                    : TraceCoverageTestFixtures.legacyFacetsJSON
                return jsonResponse(status: 200, json: body)
            }
            let body =
                isPartial
                ? TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: partialJSON)
                : #"{"traces":[],"has_more":false}"#
            return jsonResponse(status: 200, json: body)
        }
        let service = LiveTraceService(
            client: TraceCoverageTestFixtures.makeClient(transport: transport),
            traceSummariesTTL: 60,
            traceFacetsTTL: 60,
            now: { TraceCoverageTestFixtures.fixedNow }
        )

        let filter = TraceSummaryFilter(project: "game", timeRange: .last1Hour)
        let partialPage = try await service.fetchTraces(TraceSummaryQuery(filter: filter, allowPartial: true))
        let strictPage = try await service.fetchTraces(TraceSummaryQuery(filter: filter, allowPartial: false))
        #expect(partialPage.coverage?.isPartial == true)
        #expect(strictPage.coverage == nil)
        #expect(transport.attemptCount == 2)

        _ = try await service.fetchTraces(TraceSummaryQuery(filter: filter, allowPartial: true))
        _ = try await service.fetchTraces(TraceSummaryQuery(filter: filter, allowPartial: false))
        #expect(transport.attemptCount == 2)

        let partialFacets = try await service.fetchTraceFacets(TraceFacetQuery(filter: filter, allowPartial: true))
        let strictFacets = try await service.fetchTraceFacets(TraceFacetQuery(filter: filter, allowPartial: false))
        #expect(partialFacets.coverage?.isPartial == true)
        #expect(strictFacets.coverage == nil)
        #expect(transport.attemptCount == 4)
    }
}
