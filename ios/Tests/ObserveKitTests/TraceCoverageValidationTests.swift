// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("ObserveKit Trace Query Coverage Fail-Closed Validation")
struct TraceCoverageValidationTests {
    @Test("Missing fields, invalid timestamps, bad order, and changed upper bounds fail closed")
    func malformedBoundsAndRequiredFieldsFailClosed() {
        let missingLimit =
            #"{"partial":false,"requested_from":"2026-12-14T10:00:00Z","requested_to":"2026-12-14T11:00:00Z","#
            + #""effective_from":"2026-12-14T10:00:00Z","effective_to":"2026-12-14T11:00:00Z","candidates_examined":0}"#
        let missingExamined =
            #"{"partial":false,"requested_from":"2026-12-14T10:00:00Z","requested_to":"2026-12-14T11:00:00Z","#
            + #""effective_from":"2026-12-14T10:00:00Z","effective_to":"2026-12-14T11:00:00Z","candidate_limit":100}"#

        let invalidPayloads: [String] = [
            "null",
            #"{}"#,
            missingLimit,
            missingExamined,
            #"{"partial":false,"reason":null,"requested_from":"2026-12-14T10:00:00Z","#
                + #""requested_to":"2026-12-14T11:00:00Z","effective_from":"2026-12-14T10:00:00Z","#
                + #""effective_to":"2026-12-14T11:00:00Z","candidates_examined":5,"candidate_limit":100}"#,
            #"{"partial":true,"reason":null,"requested_from":"2026-12-14T10:00:00Z","#
                + #""requested_to":"2026-12-14T11:00:00Z","effective_from":"2026-12-14T10:30:00Z","#
                + #""effective_to":"2026-12-14T11:00:00Z","candidates_examined":5,"candidate_limit":100}"#,
            TraceCoverageJSONSpec(partial: false, requestedFrom: "not-a-timestamp").render(),
            TraceCoverageJSONSpec(partial: false, requestedFrom: "1765706400").render(),
            TraceCoverageJSONSpec(
                partial: false,
                requestedFrom: "2026-12-14T11:00:00Z",
                requestedTo: "2026-12-14T10:00:00Z",
                effectiveFrom: "2026-12-14T11:00:00Z",
                effectiveTo: "2026-12-14T10:00:00Z"
            ).render(),
            TraceCoverageJSONSpec(
                partial: true,
                reason: "materialized_trace_limit",
                effectiveFrom: "2026-12-14T09:59:59Z"
            ).render(),
            TraceCoverageJSONSpec(
                partial: true,
                reason: "materialized_trace_limit",
                effectiveFrom: "2026-12-14T10:30:00Z",
                effectiveTo: "2026-12-14T10:59:00Z"
            ).render(),
            TraceCoverageJSONSpec(
                partial: true,
                reason: "materialized_trace_limit",
                effectiveFrom: "2026-12-14T11:00:01Z"
            ).render(),
        ]

        assertAllRejected(invalidPayloads)
    }

    @Test("Partial/complete semantic violations and invalid counts or limits fail closed")
    func malformedPartialSemanticsAndCountsFailClosed() {
        let invalidPayloads: [String] = [
            TraceCoverageJSONSpec(partial: true, reason: "materialized_trace_limit").render(),
            TraceCoverageJSONSpec(partial: true, reason: nil, effectiveFrom: "2026-12-14T10:30:00Z").render(),
            TraceCoverageJSONSpec(
                partial: true,
                reason: "unknown_limit",
                effectiveFrom: "2026-12-14T10:30:00Z"
            ).render(),
            TraceCoverageJSONSpec(
                partial: true,
                reason: "materialized_trace_limit",
                effectiveFrom: "2026-12-14T10:30:00Z",
                candidatesExamined: 0
            ).render(),
            TraceCoverageJSONSpec(partial: false, effectiveFrom: "2026-12-14T10:15:00Z").render(),
            TraceCoverageJSONSpec(partial: false, reason: "materialized_trace_limit").render(),
            TraceCoverageJSONSpec(partial: false, candidatesExamined: -1).render(),
            TraceCoverageJSONSpec(partial: false, candidatesExamined: 0, candidateLimit: 0).render(),
            TraceCoverageJSONSpec(partial: false, candidatesExamined: 101, candidateLimit: 100).render(),
        ]

        assertAllRejected(invalidPayloads)
    }

    @Test("Strict callers reject unexpected partial results and HTTP 400 does not silently retry")
    func strictCallerRejectsUnexpectedPartialAndSurfacesHTTPFailure() async {
        let partialJSON = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            effectiveFrom: "2026-12-14T10:30:00Z"
        ).render()
        let partialTransport = StubClientTransport { _, _, operationID in
            if operationID == "queryTraceFacets" {
                return jsonResponse(status: 200, json: TraceCoverageTestFixtures.facetsJSON(coverage: partialJSON))
            }
            return jsonResponse(
                status: 200,
                json: TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: partialJSON)
            )
        }
        let client = TraceCoverageTestFixtures.makeClient(transport: partialTransport)

        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraces(
                TraceSummaryQuery(allowPartial: false),
                now: TraceCoverageTestFixtures.fixedNow
            )
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraceFacets(
                TraceFacetQuery(allowPartial: false),
                now: TraceCoverageTestFixtures.fixedNow
            )
        }
        #expect(partialTransport.attemptCount == 2)

        let badParamTransport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 400,
                json: #"{"title":"Bad Request","status":400,"detail":"unknown parameter allow_partial"}"#
            )
        }
        let badParamClient = TraceCoverageTestFixtures.makeClient(transport: badParamTransport)
        await #expect(throws: ObserveError.self) {
            _ = try await badParamClient.fetchTraces(
                TraceSummaryQuery(allowPartial: true),
                now: TraceCoverageTestFixtures.fixedNow
            )
        }
        #expect(badParamTransport.attemptCount == 1)
    }

    @Test("ObserveTracePageSequence allows candidates_examined to vary across pages")
    func pageSequenceAllowsVaryingCandidatesExamined() async throws {
        let page1Coverage = Self.makeContinuationCoverage(
            effectiveFrom: "2026-12-14T10:30:00.000000001Z", examined: 10_000)
        let page2Coverage = Self.makeContinuationCoverage(
            effectiveFrom: "2026-12-14T10:30:00.000000001Z", examined: 7_500)

        let validTransport = StubClientTransport { request, _, _ in
            let items = try? TraceCoverageTestFixtures.queryItems(from: request.path ?? "")
            let cursor = items?.first(where: { $0.name == "cursor" })?.value
            #expect(items?.first(where: { $0.name == "allow_partial" })?.value == "true")
            let body =
                cursor == nil
                ? TraceCoverageTestFixtures.pageJSON(hasMore: true, nextCursor: "cur-2", coverage: page1Coverage)
                : TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: page2Coverage)
            return jsonResponse(status: 200, json: body)
        }
        var pages: [TracePage] = []
        let validClient = TraceCoverageTestFixtures.makeClient(transport: validTransport)
        for try await page in validClient.tracePages(
            for: TraceSummaryQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        ) {
            pages.append(page)
        }
        #expect(pages.count == 2)
    }

    @Test("ObserveTracePageSequence rejects 1ns continuation coverage drift")
    func pageSequenceRejectsNanosecondContinuationDrift() async throws {
        let page1Coverage = Self.makeContinuationCoverage(
            effectiveFrom: "2026-12-14T10:30:00.000000001Z", examined: 10_000)
        let driftedPage2 = Self.makeContinuationCoverage(
            effectiveFrom: "2026-12-14T10:30:00.000000002Z", examined: 7_500)
        let mismatchTransport = StubClientTransport { request, _, _ in
            let body =
                request.path?.contains("cursor=cur-2") == true
                ? TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: driftedPage2)
                : TraceCoverageTestFixtures.pageJSON(hasMore: true, nextCursor: "cur-2", coverage: page1Coverage)
            return jsonResponse(status: 200, json: body)
        }
        let mismatchClient = TraceCoverageTestFixtures.makeClient(transport: mismatchTransport)
        var iterator = mismatchClient.tracePages(
            for: TraceSummaryQuery(allowPartial: true),
            now: TraceCoverageTestFixtures.fixedNow
        ).makeAsyncIterator()
        _ = try await iterator.next()
        await #expect(throws: ObserveError.self) {
            _ = try await iterator.next()
        }
    }

    private static func makeContinuationCoverage(effectiveFrom: String, examined: Int64) -> String {
        TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            requestedFrom: "2026-12-14T10:00:00.000000000Z",
            requestedTo: "2026-12-14T11:00:00.000000000Z",
            effectiveFrom: effectiveFrom,
            effectiveTo: "2026-12-14T11:00:00.000000000Z",
            candidatesExamined: examined,
            candidateLimit: 10_000
        ).render()
    }
}

extension TraceCoverageValidationTests {
    @Test("Facet coverage fails closed when requested bounds contradict response from or to")
    func facetCoverageRequestedBoundsMustMatchResponseWindow() async throws {
        let mismatchedFrom = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            requestedFrom: "2026-12-14T09:00:00Z",
            requestedTo: "2026-12-14T11:00:00Z",
            effectiveFrom: "2026-12-14T09:30:00Z",
            effectiveTo: "2026-12-14T11:00:00Z"
        ).render()
        let driftedFromBy1ns = TraceCoverageJSONSpec(
            partial: false,
            requestedFrom: "2026-12-14T10:00:00.000000001Z",
            requestedTo: "2026-12-14T11:00:00.000000000Z",
            effectiveFrom: "2026-12-14T10:00:00.000000001Z",
            effectiveTo: "2026-12-14T11:00:00.000000000Z"
        ).render()
        let driftedToBy1ns = TraceCoverageJSONSpec(
            partial: false,
            requestedFrom: "2026-12-14T10:00:00.000000000Z",
            requestedTo: "2026-12-14T11:00:00.000000001Z",
            effectiveFrom: "2026-12-14T10:00:00.000000000Z",
            effectiveTo: "2026-12-14T11:00:00.000000001Z"
        ).render()

        for coverage in [mismatchedFrom, driftedFromBy1ns, driftedToBy1ns] {
            let body = TraceCoverageTestFixtures.facetsJSON(coverage: coverage)
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeTraceFacets(from: Data(body.utf8))
            }
            let client = TraceCoverageTestFixtures.makeClient(
                transport: StubClientTransport { _, _, _ in jsonResponse(status: 200, json: body) }
            )
            await #expect(throws: ObserveError.self) {
                _ = try await client.fetchTraceFacets(
                    TraceFacetQuery(allowPartial: true),
                    now: TraceCoverageTestFixtures.fixedNow
                )
            }
        }

        // Equivalent instant with timezone offset matches top-level UTC window cleanly.
        let equivalentOffset = TraceCoverageJSONSpec(
            partial: true,
            reason: "materialized_trace_limit",
            requestedFrom: "2026-12-14T12:00:00+02:00",
            requestedTo: "2026-12-14T13:00:00+02:00",
            effectiveFrom: "2026-12-14T12:30:00+02:00",
            effectiveTo: "2026-12-14T13:00:00+02:00"
        ).render()
        let decoded = try ObserveWireDecoder.decodeTraceFacets(
            from: Data(TraceCoverageTestFixtures.facetsJSON(coverage: equivalentOffset).utf8)
        )
        #expect(decoded.coverage?.isPartial == true)
    }

    @Test("Explicit null coverage is rejected through ObserveClient for both traces and facets")
    func clientRejectsExplicitNullCoverage() async {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "queryTraceFacets" {
                return jsonResponse(status: 200, json: TraceCoverageTestFixtures.facetsJSON(coverage: "null"))
            }
            return jsonResponse(
                status: 200,
                json: TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: "null")
            )
        }
        let client = TraceCoverageTestFixtures.makeClient(transport: transport)
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraces(
                TraceSummaryQuery(allowPartial: true),
                now: TraceCoverageTestFixtures.fixedNow
            )
        }
        await #expect(throws: ObserveError.self) {
            _ = try await client.fetchTraceFacets(
                TraceFacetQuery(allowPartial: true),
                now: TraceCoverageTestFixtures.fixedNow
            )
        }
    }

    private func assertAllRejected(_ coveragePayloads: [String]) {
        for coverage in coveragePayloads {
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeTracePage(
                    from: Data(TraceCoverageTestFixtures.pageJSON(hasMore: false, coverage: coverage).utf8)
                )
            }
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeTraceFacets(
                    from: Data(TraceCoverageTestFixtures.facetsJSON(coverage: coverage).utf8)
                )
            }
        }
    }
}
