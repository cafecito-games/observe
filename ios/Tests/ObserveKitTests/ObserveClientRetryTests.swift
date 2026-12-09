// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient Retry and Cancellation")
struct ObserveClientRetryTests {
    @Test("Retries 5xx and transient network errors with exponential backoff and jitter")
    func retriesTransientFailuresWithBackoff() async throws {
        let sleepRecorder = SleepRecorder()
        let attemptCounter = LockedValue(0)

        let transport = StubClientTransport { _, _, _ in
            let attempt = attemptCounter.withLock { count -> Int in
                count += 1
                return count
            }
            switch attempt {
            case 1:
                throw URLError(.timedOut)
            case 2:
                return jsonResponse(status: 503, json: #"{"error":"storage busy"}"#)
            default:
                return jsonResponse(
                    status: 200,
                    json: #"{"projects":[{"id":"p1","slug":"demo","strip_ip":false,"github_configured":false}]}"#
                )
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.5, maxDelay: 8.0, jitterFactor: 0.25),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) },
            randomUnit: { 1.0 }
        )

        let result = try await client.listProjects()
        #expect(result.projects.count == 1)
        #expect(transport.attemptCount == 3)
        #expect(sleepRecorder.recorded == [.seconds(0.625), .seconds(1.25)])
    }

    @Test("Replays PATCH JSON request body across transient retries")
    func replaysRequestBodyOnRetry() async throws {
        let sleepRecorder = SleepRecorder()
        let attemptCounter = LockedValue(0)

        let transport = StubClientTransport { _, _, _ in
            let attempt = attemptCounter.withLock { count -> Int in
                count += 1
                return count
            }
            if attempt == 1 {
                return jsonResponse(status: 502, json: #"{"error":"bad gateway"}"#)
            }
            return jsonResponse(status: 200, json: Self.resolvedIssueJSON)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.25, maxDelay: 2.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        let updated = try await client.patchIssue(groupID: "grp-42", status: .resolved)
        #expect(updated.status == .resolved)
        #expect(transport.attemptCount == 2)
        #expect(sleepRecorder.recorded == [.seconds(0.25)])

        let recorded = transport.recordedRequests
        #expect(recorded.count == 2)
        #expect(recorded[0].bodyData == recorded[1].bodyData)
        let firstBodyText = String(data: recorded[0].bodyData ?? Data(), encoding: .utf8) ?? ""
        #expect(firstBodyText.contains("\"resolved\""))
    }

    @Test("Respects HTTP 429 Retry-After delta seconds and HTTP-date headers")
    func respectsRetryAfterOnRateLimit() async throws {
        let sleepRecorder = SleepRecorder()
        let fixedNow = Date(timeIntervalSince1970: 1_796_644_800)
        let attemptCounter = LockedValue(0)

        let transport = StubClientTransport { _, _, _ in
            let attempt = attemptCounter.withLock { count -> Int in
                count += 1
                return count
            }
            switch attempt {
            case 1:
                return jsonResponse(
                    status: 429,
                    json: #"{"error":"rate limit exceeded"}"#,
                    headers: [.retryAfter: "2"]
                )
            case 2:
                return jsonResponse(
                    status: 429,
                    json: #"{"error":"still rate limited"}"#,
                    headers: [.retryAfter: "Mon, 07 Dec 2026 12:00:05 GMT"]
                )
            default:
                return jsonResponse(status: 200, json: #"{"projects":[]}"#)
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(
                maxRetries: 3,
                baseDelay: 0.5,
                maxDelay: 8.0,
                maxRetryAfter: 30.0,
                jitterFactor: 0
            ),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) },
            now: { fixedNow }
        )

        _ = try await client.listProjects()
        #expect(transport.attemptCount == 3)
        #expect(sleepRecorder.recorded == [.seconds(2), .seconds(5)])
    }

    @Test("Fails fast on HTTP 429 when Retry-After exceeds maxRetryAfter cap")
    func failsFastWhenRetryAfterExceedsCap() async {
        let sleepRecorder = SleepRecorder()
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 429,
                json: #"{"error":"cooldown active"}"#,
                headers: [.retryAfter: "120"]
            )
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(
                maxRetries: 3,
                baseDelay: 0.5,
                maxDelay: 8.0,
                maxRetryAfter: 30.0,
                jitterFactor: 0
            ),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        do {
            _ = try await client.listProjects()
            Issue.record("Expected rateLimited error")
        } catch let error as ObserveError {
            #expect(error == .rateLimited(retryAfter: 120, message: "cooldown active"))
            #expect(error.isRetryable)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)
    }

    @Test("Surfaces serverError after exhausting transient retries")
    func surfacesServerErrorAfterExhaustingRetries() async {
        let sleepRecorder = SleepRecorder()
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 500, json: #"{"error":"database locked"}"#)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        do {
            _ = try await client.getStats()
            Issue.record("Expected serverError")
        } catch let error as ObserveError {
            #expect(error == .serverError(statusCode: 500, message: "database locked"))
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 3)
        #expect(sleepRecorder.recorded == [.seconds(0.1), .seconds(0.2)])
    }

    private static let resolvedIssueJSON = """
        {
          "group_id": "grp-42",
          "project_id": "proj-1",
          "status": "resolved",
          "level": "error",
          "title": "Null pointer",
          "first_seen": "2026-12-07T10:00:00Z",
          "last_seen": "2026-12-07T12:00:00Z",
          "event_count": 7,
          "last_event_id": "evt-9"
        }
        """
}

@Suite("ObserveClient Cancellation")
struct ObserveClientCancellationTests {
    @Test("Cancelling a Task cancels an in-flight transport request without retrying")
    func cancellingTaskCancelsInFlightRequest() async {
        let gate = AsyncSignal()
        let cancelledFlag = LockedValue(false)
        let sleepRecorder = SleepRecorder()

        let transport = StubClientTransport { _, _, _ in
            await gate.signal()
            return try await withTaskCancellationHandler {
                try await Task.sleep(for: .seconds(60))
                return jsonResponse(status: 200, json: #"{"projects":[]}"#)
            } onCancel: {
                cancelledFlag.withLock { $0 = true }
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        let task = Task {
            try await client.listProjects()
        }

        await gate.wait()
        task.cancel()

        do {
            _ = try await task.value
            Issue.record("Expected cancellation error")
        } catch let error as ObserveError {
            #expect(error == .cancelled)
            #expect(!error.isRetryable)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(cancelledFlag.withLock { $0 })
        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)
    }

    @Test("Cancelling a Task during retry backoff terminates immediately without another attempt")
    func cancellingTaskDuringBackoffStopsRetrying() async {
        let sleepStarted = AsyncSignal()
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 503, json: #"{"error":"unavailable"}"#)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 10.0, maxDelay: 30.0, jitterFactor: 0),
            transport: transport,
            sleep: { _ in
                await sleepStarted.signal()
                try await Task.sleep(for: .seconds(60))
            }
        )

        let task = Task {
            try await client.listProjects()
        }

        await sleepStarted.wait()
        task.cancel()

        do {
            _ = try await task.value
            Issue.record("Expected cancellation during backoff")
        } catch let error as ObserveError {
            #expect(error == .cancelled)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
    }

    @Test("Cancelling while streaming a 401 error body surfaces cancelled instead of unauthorized")
    func cancellingDuringErrorBodyCollectionSurfacesCancelled() async {
        let bodyReadStarted = AsyncSignal()
        let transport = StubClientTransport { _, _, _ in
            let stream = AsyncThrowingStream<ArraySlice<UInt8>, any Error> { continuation in
                let producer = Task {
                    await bodyReadStarted.signal()
                    do {
                        try await Task.sleep(for: .seconds(60))
                        continuation.finish()
                    } catch {
                        continuation.finish(throwing: error)
                    }
                }
                continuation.onTermination = { _ in
                    producer.cancel()
                }
            }
            let response = HTTPResponse(
                status: .unauthorized,
                headerFields: [.contentType: "application/json"]
            )
            return (response, HTTPBody(stream, length: .unknown))
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
            transport: transport
        )

        let task = Task {
            try await client.listProjects()
        }

        await bodyReadStarted.wait()
        task.cancel()

        do {
            _ = try await task.value
            Issue.record("Expected cancelled error while streaming error body")
        } catch let error as ObserveError {
            #expect(error == .cancelled)
            #expect(!error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
    }
}
