// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient Log Tail")
struct ObserveClientLogTailTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    private struct HTTPStatusCase {
        let status: Int
        let bodyJSON: String
        let expected: ObserveError
    }

    @Test("Encodes repeated attr=key=value and filters consistently for both paginated and tail log queries")
    func encodesRepeatedAttrForPaginatedAndTailQueries() async throws {
        let query = Self.makeFullFilterQuery()
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "tailLogs" {
                var headers = HTTPFields()
                headers[.contentType] = "text/event-stream"
                return (HTTPResponse(status: .ok, headerFields: headers), HTTPBody(Data(": connected\n\n".utf8)))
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
        for try await _ in client.tailLogs(query, now: Self.fixedNow) {}

        #expect(transport.recordedRequests.count == 2)
        let paginatedPath = try #require(transport.recordedRequests[0].request.path)
        let tailRequest = transport.recordedRequests[1].request
        let tailPath = try #require(tailRequest.path)

        #expect(tailRequest.headerFields[.accept] == "text/event-stream")
        #expect(tailRequest.headerFields[.cacheControl] == "no-cache")
        #expect(tailRequest.headerFields[.authorization] == "Bearer obs_dev_secret")

        try assertEncodedQueryParameters(paginatedPath: paginatedPath, tailPath: tailPath)
    }

    @Test("Encodes both from and to on tail query for absolute windows")
    func encodesAbsoluteWindowBoundsOnTailQuery() throws {
        let start = Date(timeIntervalSince1970: 1_765_200_000)
        let end = Date(timeIntervalSince1970: 1_765_203_600)
        let path = LogTailQueryEncoder.pathAndQuery(
            for: LogQuery(timeRange: .absolute(from: start, to: end))
        )
        let items = try queryItems(from: path)
        #expect(items.first(where: { $0.name == "from" })?.value != nil)
        #expect(items.first(where: { $0.name == "to" })?.value != nil)
    }

    @Test("Streams chunked SSE frames split mid-field and flushes unterminated final event")
    func streamsChunkedSSEFramesAndUnterminatedFinalRecord() async throws {
        let frame1 =
            #"data: {"id":101,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","#
            + #""level":"error","severity":17,"service":"checkout-api","body":"first 🔥"}"#
            + "\n\n"
        let frame2NoNewline =
            #"data: {"id":102,"timestamp":"2026-12-08T15:25:15.100000Z","project_id":"1","#
            + #""level":"warn","severity":13,"service":"checkout-api","body":"unterminated"}"#
        let fullPayload = Array((": connected\n\n" + frame1 + ": keepalive\n\n" + frame2NoNewline).utf8)

        let chunkStream = AsyncStream<ArraySlice<UInt8>> { continuation in
            var index = 0
            while index < fullPayload.count {
                let end = min(index + 7, fullPayload.count)
                continuation.yield(fullPayload[index..<end])
                index = end
            }
            continuation.finish()
        }

        let transport = StubClientTransport { _, _, _ in
            var headers = HTTPFields()
            headers[.contentType] = "text/event-stream"
            let body = HTTPBody(chunkStream, length: .unknown)
            return (HTTPResponse(status: .ok, headerFields: headers), body)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        var received: [LogRecord] = []
        for try await record in client.tailLogs(LogQuery(), now: Self.fixedNow) {
            received.append(record)
        }

        #expect(received.count == 2)
        #expect(received[0].recordID == 101)
        #expect(received[0].body == "first 🔥")
        #expect(received[1].recordID == 102)
        #expect(received[1].body == "unterminated")
    }

    @Test("Surfaces mid-stream SSE error events as typed ObserveError")
    func surfacesMidStreamErrorEvent() async throws {
        let payload =
            """
            : connected

            data: {"id":1,"timestamp":"2026-12-08T15:25:14Z","project_id":"1","level":"info","severity":9,"body":"ok"}

            event: error
            data: {"error":"backend stream reset"}

            """
        let transport = StubClientTransport { _, _, _ in
            var headers = HTTPFields()
            headers[.contentType] = "text/event-stream"
            return (HTTPResponse(status: .ok, headerFields: headers), HTTPBody(Data(payload.utf8)))
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        var receivedBodies: [String] = []
        do {
            for try await record in client.tailLogs() {
                receivedBodies.append(record.body)
            }
            Issue.record("Expected mid-stream error")
        } catch let error as ObserveError {
            #expect(receivedBodies == ["ok"])
            #expect(error == .serverError(statusCode: 500, message: "backend stream reset"))
        }
    }

    @Test("Classifies non-2xx tail responses without swallowing non-retryable auth or bad request errors")
    func classifiesHTTPFailureStatuses() async {
        let cases: [HTTPStatusCase] = [
            HTTPStatusCase(
                status: 401,
                bodyJSON: #"{"error":"token revoked"}"#,
                expected: .unauthorized(statusCode: 401, message: "token revoked")
            ),
            HTTPStatusCase(
                status: 400,
                bodyJSON: #"{"error":"invalid attr filter"}"#,
                expected: .badRequest(statusCode: 400, message: "invalid attr filter")
            ),
            HTTPStatusCase(
                status: 503,
                bodyJSON: #"{"error":"shutting down"}"#,
                expected: .serverError(statusCode: 503, message: "shutting down")
            ),
        ]

        for testCase in cases {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(status: testCase.status, json: testCase.bodyJSON)
            }
            let client = ObserveClient(
                baseURL: ObserveTestFixtures.baseURL,
                bearerToken: "obs_dev_secret",
                retryPolicy: .disabled,
                transport: transport
            )

            do {
                for try await _ in client.tailLogs() {}
                Issue.record("Expected error \(testCase.expected) for HTTP \(testCase.status)")
            } catch let error as ObserveError {
                #expect(error == testCase.expected)
            } catch {
                Issue.record("Unexpected non-ObserveError: \(error)")
            }
        }
    }

    private static func makeFullFilterQuery() -> LogQuery {
        LogQuery(
            project: "game-server",
            timeRange: .last15Minutes,
            search: "timeout",
            levels: [.error, .warn],
            service: "checkout-api",
            serverID: "lhr-api-3",
            environment: "production",
            release: "v2.18.0",
            traceID: "4b249cf4dce705a954ec4af56d2cf106",
            attributes: [
                "env": "prod",
                "region": "eu",
                "url": "https://x?a=b&c=d+1",
            ],
            limit: 50
        )
    }

    private func assertEncodedQueryParameters(paginatedPath: String, tailPath: String) throws {
        let paginatedItems = try queryItems(from: paginatedPath)
        let tailItems = try queryItems(from: tailPath)

        let expectedAttrs = ["env=prod", "region=eu", #"url=https://x\?a=b&c=d+1"#]
        #expect(paginatedItems.filter { $0.name == "attr" }.map(\.value) == expectedAttrs)
        #expect(tailItems.filter { $0.name == "attr" }.map(\.value) == expectedAttrs)
        #expect(paginatedItems.allSatisfy { !$0.name.hasPrefix("attr.") })
        #expect(tailItems.allSatisfy { !$0.name.hasPrefix("attr.") })
        #expect(tailPath.contains("%2B1"))

        #expect(paginatedItems.first(where: { $0.name == "from" })?.value != nil)
        #expect(paginatedItems.first(where: { $0.name == "to" })?.value != nil)
        #expect(tailItems.first(where: { $0.name == "from" })?.value != nil)
        #expect(tailItems.first(where: { $0.name == "to" }) == nil)

        #expect(tailItems.first(where: { $0.name == "q" })?.value == "timeout")
        #expect(tailItems.filter { $0.name == "level" }.map(\.value) == ["error", "warn"])
        #expect(tailItems.first(where: { $0.name == "service" })?.value == "checkout-api")
        #expect(tailItems.first(where: { $0.name == "server_id" })?.value == "lhr-api-3")
        #expect(tailItems.first(where: { $0.name == "env" })?.value == "production")
        #expect(tailItems.first(where: { $0.name == "release" })?.value == "v2.18.0")
        #expect(tailItems.first(where: { $0.name == "trace_id" })?.value == "4b249cf4dce705a954ec4af56d2cf106")
    }

    private func queryItems(from path: String) throws -> [URLQueryItem] {
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        return components.queryItems ?? []
    }
}

@Suite("ObserveClient Log Tail Transport and Buffering")
struct ObserveClientLogTailTransportTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    @Test("PinnedURLSessionTransport rejects insecure HTTP base URL when certificate fingerprint is pinned")
    func rejectsNonHTTPSWhenPinned() async throws {
        let pin = try #require(
            CertificateFingerprint(
                rawValue: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            )
        )
        let insecureURL = try #require(URL(string: "http://observe.example.com:8081"))
        let transport = PinnedURLSessionTransport(baseURL: insecureURL, pinnedFingerprint: pin)
        defer { transport.invalidate() }

        let request = HTTPRequest(method: .get, scheme: nil, authority: nil, path: "/v1/logs/tail")
        do {
            try await transport.withStream(
                request,
                baseURL: insecureURL,
                operationID: "tailLogs",
                onResponse: { _ in .continueReading },
                onChunk: { _ in .continueReading }
            )
            Issue.record("Expected .fingerprintMismatch")
        } catch let error as ObserveError {
            #expect(error == .fingerprintMismatch(expected: pin.canonicalString, actual: nil))
            #expect(!error.isRetryable)
        }
    }

    @Test("Bounds unread SSE tail records with bufferingNewest so bursts evict oldest instead of growing unboundedly")
    func boundsPendingRecordsWithBufferingNewest() async throws {
        let burstPayload = (1...8).map { index in
            #"data: {"id":\#(index),"timestamp":"2026-12-08T15:25:14Z","project_id":"1","#
                + #""level":"error","severity":17,"body":"burst-\#(index)"}"#
                + "\n\n"
        }.joined()
        let producedSignal = AsyncSignal()

        let transport = StubClientTransport { _, _, _ in
            var headers = HTTPFields()
            headers[.contentType] = "text/event-stream"
            let stream = AsyncStream<ArraySlice<UInt8>> { continuation in
                continuation.yield(Array(burstPayload.utf8)[...])
                continuation.finish()
                Task {
                    await producedSignal.signal()
                }
            }
            return (HTTPResponse(status: .ok, headerFields: headers), HTTPBody(stream, length: .unknown))
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        let tailStream = client.tailLogs(LogQuery(), now: Self.fixedNow, bufferLimit: 3)
        await producedSignal.wait()
        try await Task.sleep(for: .milliseconds(30))

        var receivedIDs: [Int64] = []
        for try await record in tailStream {
            if let recordID = record.recordID {
                receivedIDs.append(recordID)
            }
        }

        #expect(receivedIDs == [6, 7, 8])
    }

    @Test("Preserves non-2xx HTTP classification when the error response body drops mid-stream")
    func preservesNon2xxStatusWhenErrorBodyDrops() async {
        let transport = StubClientTransport { _, _, _ in
            var headers = HTTPFields()
            headers[.contentType] = "application/json"
            let failingBodyStream = AsyncThrowingStream<ArraySlice<UInt8>, any Error> { continuation in
                continuation.yield(Array(#"{"error":"token revoked"}"#.utf8)[...])
                continuation.finish(throwing: URLError(.networkConnectionLost))
            }
            return (
                HTTPResponse(status: .unauthorized, headerFields: headers),
                HTTPBody(failingBodyStream, length: .unknown)
            )
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport
        )

        do {
            for try await _ in client.tailLogs(LogQuery(), now: Self.fixedNow) {}
            Issue.record("Expected .unauthorized error")
        } catch let error as ObserveError {
            #expect(error == .unauthorized(statusCode: 401, message: "token revoked"))
            #expect(!error.isRetryable)
            #expect(error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }
    }

    @Test("PinnedURLSessionTransport resolves subpath base URLs and preserves percent-encoded tail query")
    func resolvesSubpathBaseURLForStreamingRequest() throws {
        let baseURL = try #require(URL(string: "https://observe.example.com/observe/"))
        var request = HTTPRequest(
            method: .get,
            scheme: nil,
            authority: nil,
            path: "/v1/logs/tail?attr=url%3Dhttps%3A%2F%2Fx%3Fa%3Db%2B1"
        )
        request.headerFields[.accept] = "text/event-stream"

        let urlRequest = try PinnedURLSessionTransport.makeURLRequest(from: request, baseURL: baseURL)
        #expect(
            urlRequest.url?.absoluteString
                == "https://observe.example.com/observe/v1/logs/tail?attr=url%3Dhttps%3A%2F%2Fx%3Fa%3Db%2B1"
        )
        #expect(urlRequest.value(forHTTPHeaderField: "Accept") == "text/event-stream")
    }
}
