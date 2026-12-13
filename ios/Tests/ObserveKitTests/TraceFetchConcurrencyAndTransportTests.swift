// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private func isExecutingOnMainThread() -> Bool {
    Thread.isMainThread
}

/// Deterministic, non-blocking synchronization barrier for holding an off-actor trace decode
/// in flight until a test explicitly releases it, avoiding cooperative thread-pool starvation.
private final class TestDecodeBarrier: Sendable {
    private struct EnterOutcome: Sendable {
        let alreadyReleased: Bool
        let entryWaiters: [CheckedContinuation<Void, Never>]
    }

    private struct State: Sendable {
        var entered: Bool = false
        var released: Bool = false
        var entryWaiters: [CheckedContinuation<Void, Never>] = []
        var releaseWaiters: [CheckedContinuation<Void, Never>] = []
    }

    private let state = LockedValue(State())

    func enterAndWaitForRelease() async {
        await withCheckedContinuation { continuation in
            let outcome = state.withLock { currentState -> EnterOutcome in
                currentState.entered = true
                let waiters = currentState.entryWaiters
                currentState.entryWaiters.removeAll()
                if currentState.released {
                    return EnterOutcome(alreadyReleased: true, entryWaiters: waiters)
                }
                currentState.releaseWaiters.append(continuation)
                return EnterOutcome(alreadyReleased: false, entryWaiters: waiters)
            }
            for waiter in outcome.entryWaiters {
                waiter.resume()
            }
            if outcome.alreadyReleased {
                continuation.resume()
            }
        }
    }

    func waitUntilEntered() async {
        await withCheckedContinuation { continuation in
            let alreadyEntered = state.withLock { currentState -> Bool in
                if currentState.entered {
                    return true
                }
                currentState.entryWaiters.append(continuation)
                return false
            }
            if alreadyEntered {
                continuation.resume()
            }
        }
    }

    func release() {
        let waiters = state.withLock { currentState -> [CheckedContinuation<Void, Never>] in
            currentState.released = true
            let pending = currentState.releaseWaiters
            currentState.releaseWaiters.removeAll()
            return pending
        }
        for waiter in waiters {
            waiter.resume()
        }
    }
}

@Suite("ObserveKit Off-Actor Trace Fetch & Buffered Transport")
struct TraceFetchConcurrencyAndTransportTests {
    @Test("fetchTrace decodes and maps off ObserveClient actor so concurrent client calls are not stalled")
    func fetchTraceRunsDecodingAndMappingOffObserveClientActor() async throws {
        let decodeBarrier = TestDecodeBarrier()
        let callerIsolationWasNil = LockedValue<Bool?>(nil)
        let decodedOnMainThread = LockedValue(false)
        let resumedOnMainThread = LockedValue(false)

        let transport = StubClientTransport { _, _, operationID in
            switch operationID {
            case Operations.getTrace.id:
                return jsonResponse(
                    status: 200,
                    json: #"{"trace_id":"t-concurrent","transactions":[],"logs":[],"events":[]}"#
                )
            case Operations.getHealthz.id:
                return jsonResponse(status: 200, json: #"{"status":"ok"}"#)
            default:
                return jsonResponse(status: 404, json: "{}")
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret",
            retryPolicy: .disabled,
            transport: transport,
            decodeTraceBundle: { data, callerIsolation in
                callerIsolationWasNil.withLock { $0 = (callerIsolation == nil) }
                decodedOnMainThread.withLock { $0 = isExecutingOnMainThread() }
                await decodeBarrier.enterAndWaitForRelease()
                resumedOnMainThread.withLock { $0 = isExecutingOnMainThread() }
                return try TraceBundleDecoder.decode(from: data)
            }
        )

        let traceTask = Task { @MainActor in
            try await client.fetchTrace(traceID: "t-concurrent")
        }
        defer { decodeBarrier.release() }

        await decodeBarrier.waitUntilEntered()

        let hasToken = await client.hasBearerToken
        #expect(hasToken)
        let health = try await client.fetchHealth()
        #expect(health == .ok)

        decodeBarrier.release()

        let bundle = try await traceTask.value
        #expect(bundle.traceID == "t-concurrent")
        #expect(callerIsolationWasNil.withLock { $0 } == true)
        #expect(!decodedOnMainThread.withLock { $0 })
        #expect(!resumedOnMainThread.withLock { $0 })
    }

    @Test("fetchTrace validates traceID, percent-encodes path, applies auth, and retries transient failures")
    func fetchTraceHTTPContractAndRetryHandling() async throws {
        let attemptCounter = LockedValue(0)
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == Operations.getTrace.id)
            let attempt = attemptCounter.withLock { count -> Int in
                count += 1
                return count
            }
            if request.path?.contains("retry-trace") == true, attempt == 1 {
                return jsonResponse(status: 503, json: #"{"detail":"temporary outage"}"#)
            }
            return jsonResponse(
                status: 200,
                json: #"{"trace_id":"retry-trace","transactions":[],"logs":[],"events":[]}"#
            )
        }

        let sleepRecorder = SleepRecorder()
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_trace_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.05, maxDelay: 0.1, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        await #expect(throws: ObserveError.badRequest(statusCode: 400, message: "trace_id is required")) {
            _ = try await client.fetchTrace(traceID: "   ")
        }
        #expect(transport.recordedRequests.isEmpty)

        let retried = try await client.fetchTrace(traceID: "retry-trace")
        #expect(retried.traceID == "retry-trace")
        #expect(sleepRecorder.recorded.count == 1)
        let firstRequest = try #require(transport.recordedRequests.first)
        #expect(firstRequest.request.headerFields[.authorization] == "Bearer obs_dev_trace_token")
        #expect(firstRequest.request.headerFields[.accept] == "application/json")

        _ = try await client.fetchTrace(traceID: "trace/with?special#chars")
        let encodedRequest = try #require(transport.recordedRequests.last)
        #expect(encodedRequest.request.path == "/v1/traces/trace%2Fwith%3Fspecial%23chars")
    }

    @Test("fetchTrace maps unexpected 2xx statuses and empty 200 bodies fail-closed")
    func fetchTraceUnexpectedStatusAndEmptyBody() async throws {
        let transport = StubClientTransport { request, _, _ in
            if request.path?.contains("no-content") == true {
                return (HTTPResponse(status: .noContent), nil)
            }
            return (HTTPResponse(status: .ok), nil)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_trace_token",
            retryPolicy: .disabled,
            transport: transport
        )

        await #expect(throws: ObserveError.transport(message: "Unexpected HTTP status code 204.")) {
            _ = try await client.fetchTrace(traceID: "no-content")
        }

        do {
            _ = try await client.fetchTrace(traceID: "empty-body")
            Issue.record("Expected decodingFailed for empty 200 response body")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected .decodingFailed, got \(error)")
                return
            }
        }
    }

    @Test("PinnedURLSessionTransport uses buffered mode for unary requests while keeping streaming on streamingSession")
    func pinnedURLSessionTransportUsesBufferedUnaryMode() async throws {
        let largePayload = Data(repeating: 0x41, count: 96 * 1024)
        BufferedTransportURLProtocol.setResponse(statusCode: 200, contentType: "application/json", data: largePayload)
        defer { BufferedTransportURLProtocol.reset() }

        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [BufferedTransportURLProtocol.self]

        let transport = PinnedURLSessionTransport(
            baseURL: ObserveTestFixtures.baseURL,
            pinnedFingerprint: nil,
            configuration: configuration
        )
        defer { transport.invalidate() }

        let request = HTTPRequest(method: .get, scheme: nil, authority: nil, path: "/v1/traces/large")
        let (response, responseBody) = try await transport.send(
            request,
            body: nil,
            baseURL: ObserveTestFixtures.baseURL,
            operationID: Operations.getTrace.id
        )

        #expect(response.status == .ok)
        let body = try #require(responseBody)
        #expect(body.iterationBehavior == .multiple)
        let collected = try await Data(collecting: body, upTo: 256 * 1024)
        #expect(collected == largePayload)

        let streamPayload = Data("event: log\ndata: {}\n\n".utf8)
        BufferedTransportURLProtocol.setResponse(
            statusCode: 200,
            contentType: "text/event-stream",
            data: streamPayload
        )
        var streamed = Data()
        try await transport.withStream(
            HTTPRequest(method: .get, scheme: nil, authority: nil, path: "/v1/logs/tail"),
            baseURL: ObserveTestFixtures.baseURL,
            operationID: "tailLogs",
            onResponse: { streamResponse in
                #expect(streamResponse.status == .ok)
                return .continueReading
            },
            onChunk: { chunk in
                streamed.append(chunk)
                return .continueReading
            }
        )
        #expect(streamed == streamPayload)
    }
}

private final class BufferedTransportURLProtocol: URLProtocol, @unchecked Sendable {
    private struct StubResponse: Sendable {
        let statusCode: Int
        let contentType: String
        let data: Data
    }

    private static let responseState = LockedValue<StubResponse?>(nil)

    static func setResponse(statusCode: Int, contentType: String, data: Data) {
        responseState.withLock { $0 = StubResponse(statusCode: statusCode, contentType: contentType, data: data) }
    }

    static func reset() {
        responseState.withLock { $0 = nil }
    }

    override static func canInit(with request: URLRequest) -> Bool { true }
    override static func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let stub = Self.responseState.withLock({ $0 }), let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        guard
            let response = HTTPURLResponse(
                url: url,
                statusCode: stub.statusCode,
                httpVersion: "HTTP/1.1",
                headerFields: [
                    "Content-Type": stub.contentType,
                    "Content-Length": String(stub.data.count),
                ]
            )
        else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: stub.data)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
