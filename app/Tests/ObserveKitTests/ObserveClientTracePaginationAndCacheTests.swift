// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveKit Trace Pagination Sequence & LiveTraceService Cache")
struct TracePaginationAndCacheTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    @Test("ObserveTraceSummarySequence iterates across multiple pages and stops on early break")
    func traceSummarySequenceMultiPageAndEarlyBreak() async throws {
        let transport = StubClientTransport { request, _, _ in
            let components = URLComponents(string: "https://observe.example.com" + (request.path ?? ""))
            let cursor = components?.queryItems?.first(where: { $0.name == "cursor" })?.value
            switch cursor {
            case nil:
                return jsonResponse(status: 200, json: Self.pageJSON(traceID: "t1", nextCursor: "cur-2", hasMore: true))
            case "cur-2":
                return jsonResponse(status: 200, json: Self.pageJSON(traceID: "t2", nextCursor: nil, hasMore: false))
            default:
                return jsonResponse(status: 400, json: #"{"detail":"unexpected cursor"}"#)
            }
        }
        let client = makeClient(transport: transport)

        var traceIDs: [String] = []
        for try await summary in client.traceSummaries(for: TraceSummaryQuery(limit: 1), now: Self.fixedNow) {
            traceIDs.append(summary.traceID)
        }
        #expect(traceIDs == ["t1", "t2"])
        #expect(transport.attemptCount == 2)

        var firstOnly: String?
        for try await summary in client.traceSummaries(for: TraceSummaryQuery(limit: 1), now: Self.fixedNow) {
            firstOnly = summary.traceID
            break
        }
        #expect(firstOnly == "t1")
        #expect(transport.attemptCount == 3)
    }

    @Test("ObserveTracePageSequence fails closed on repeated cursor and respects cancellation")
    func tracePageSequenceRepeatedCursorAndCancellation() async throws {
        let stuckTransport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: Self.pageJSON(traceID: "t-stuck", nextCursor: "cur-same", hasMore: true))
        }
        let stuckClient = makeClient(transport: stuckTransport)
        var iterator = stuckClient.tracePages(for: TraceSummaryQuery(), now: Self.fixedNow).makeAsyncIterator()
        let firstPage = try await iterator.next()
        #expect(firstPage?.traces.map(\.traceID) == ["t-stuck"])
        await #expect(throws: ObserveError.self) {
            _ = try await iterator.next()
        }
        #expect(try await iterator.next() == nil)
        #expect(stuckTransport.attemptCount == 2)

        let page2Started = AsyncSignal()
        let cancelTransport = StubClientTransport { request, _, _ in
            if request.path?.contains("cursor=cur-2") == true {
                await page2Started.signal()
                try await Task.sleep(for: .seconds(60))
            }
            return jsonResponse(status: 200, json: Self.pageJSON(traceID: "t1", nextCursor: "cur-2", hasMore: true))
        }
        let cancelClient = makeClient(transport: cancelTransport)
        let task = Task {
            var count = 0
            for try await _ in cancelClient.tracePages(for: TraceSummaryQuery(), now: Self.fixedNow) {
                count += 1
            }
            return count
        }
        await page2Started.wait()
        task.cancel()
        do {
            _ = try await task.value
            Issue.record("Expected cancellation")
        } catch let error as ObserveError {
            #expect(error == .cancelled)
        }
        #expect(cancelTransport.attemptCount == 2)
    }

    @Test("LiveTraceService caches pages and facets independently and invalidates list caches without evicting details")
    func liveTraceServiceCachingAndInvalidation() async throws {
        let clockBox = LockedValue(Self.fixedNow)
        let transport = StubClientTransport { _, _, operationID in
            switch operationID {
            case "queryTraces":
                return jsonResponse(status: 200, json: Self.pageJSON(traceID: "t1", nextCursor: nil, hasMore: false))
            case "queryTraceFacets":
                return jsonResponse(status: 200, json: Self.emptyFacetsJSON)
            case "getTrace":
                return jsonResponse(
                    status: 200,
                    json: #"{"trace_id":"t1","transactions":[],"logs":[],"events":[]}"#
                )
            default:
                return jsonResponse(status: 404, json: "{}")
            }
        }
        let service = LiveTraceService(
            client: makeClient(transport: transport),
            traceSummariesTTL: 30,
            traceFacetsTTL: 30,
            traceTTL: 120,
            now: { clockBox.withLock { $0 } }
        )

        let query1 = TraceSummaryQuery(services: ["b", "a"], limit: 50)
        let query2 = TraceSummaryQuery(services: ["a", "b"], limit: 50)
        _ = try await service.fetchTraces(query1)
        _ = try await service.fetchTraces(query2)
        _ = try await service.fetchTraceFacets(TraceFacetQuery(services: ["a", "b"]))
        _ = try await service.fetchTraceFacets(TraceFacetQuery(services: ["b", "a"]))
        _ = try await service.fetchTrace(traceID: "t1")
        _ = try await service.fetchTrace(traceID: "t1")
        #expect(transport.recordedRequests.count == 3)

        await service.invalidateTraceListCaches()
        _ = try await service.fetchTraces(query1)
        _ = try await service.fetchTraceFacets(TraceFacetQuery(services: ["a", "b"]))
        _ = try await service.fetchTrace(traceID: "t1")
        #expect(transport.recordedRequests.count == 5)

        clockBox.withLock { $0 = Self.fixedNow.addingTimeInterval(31) }
        _ = try await service.fetchTraces(query1)
        _ = try await service.fetchTraceFacets(TraceFacetQuery(services: ["a", "b"]))
        #expect(transport.recordedRequests.count == 7)

        await service.invalidateCache()
        _ = try await service.fetchTrace(traceID: "t1")
        #expect(transport.recordedRequests.count == 8)
    }

    @Test("GET /v1/traces/{trace_id} maps 404 problem responses to ObserveError.notFound without retry or cache")
    func getTraceNotFoundMapsToObserveErrorNotFoundWithoutRetryOrCache() async {
        let sleepRecorder = SleepRecorder()
        let transport = StubClientTransport { _, _, operationID in
            #expect(operationID == "getTrace")
            var headers = HTTPFields()
            headers[.contentType] = "application/problem+json"
            let response = HTTPResponse(status: .notFound, headerFields: headers)
            let body = HTTPBody(
                Data(#"{"title":"Not Found","status":404,"detail":"trace not found"}"#.utf8)
            )
            return (response, body)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.25, maxDelay: 2.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        let missingID = "00000000000000000000000000000000"
        await #expect(throws: ObserveError.notFound(message: "trace not found")) {
            _ = try await client.fetchTrace(traceID: missingID)
        }
        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)

        let service = LiveTraceService(client: client, traceTTL: 120)
        await #expect(throws: ObserveError.notFound(message: "trace not found")) {
            _ = try await service.fetchTrace(traceID: missingID)
        }
        await #expect(throws: ObserveError.notFound(message: "trace not found")) {
            _ = try await service.fetchTrace(traceID: missingID)
        }
        #expect(transport.attemptCount == 3)
    }

    private func makeClient(transport: any ClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )
    }

    private static let emptyFacetsJSON =
        #"{"from":"2026-12-08T15:10:14Z","to":"2026-12-08T15:25:14Z","#
        + #""matching_traces":0,"fields":[],"fields_truncated":false}"#

    private static func pageJSON(traceID: String, nextCursor: String?, hasMore: Bool) -> String {
        let cursorField = nextCursor.map { #","next_cursor":"\#($0)""# } ?? ""
        return """
            {
              "traces": [
                {
                  "trace_id": "\(traceID)",
                  "name": "POST /checkout",
                  "started_at": "2026-12-10T03:00:00Z",
                  "last_activity_at": "2026-12-10T03:00:01Z",
                  "duration_ms": 125.5,
                  "services": ["checkout-api"],
                  "span_count": 4,
                  "transaction_count": 2,
                  "error_count": 0
                }
              ],
              "has_more": \(hasMore ? "true" : "false")\(cursorField)
            }
            """
    }
}
