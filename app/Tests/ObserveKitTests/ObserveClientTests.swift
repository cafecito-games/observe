// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient")
struct ObserveClientTests {
    private struct NonRetryableStatusCase {
        let status: Int
        let body: String
        let expected: ObserveError
    }

    @Test("Applies bearer auth to authenticated requests and omits it on unauthenticated probes")
    func appliesBearerAuthSelectively() async throws {
        let transport = StubClientTransport { request, _, operationID in
            switch operationID {
            case Operations.getHealthz.id:
                return jsonResponse(status: 200, json: #"{"status":"ok"}"#)
            case Operations.getReadyz.id:
                var problemHeaders = HTTPFields()
                problemHeaders[.contentType] = "application/problem+json"
                let response = HTTPResponse(status: .serviceUnavailable, headerFields: problemHeaders)
                let body = #"{"title":"Service Unavailable","status":503,"detail":"not ready"}"#
                return (response, HTTPBody(Data(body.utf8)))
            case Operations.getAlerts.id:
                return jsonResponse(status: 200, json: ObserveSamplePayloads.alertsJSON)
            default:
                Issue.record("Unexpected operation \(operationID) for path \(request.path ?? "")")
                return jsonResponse(status: 500, json: #"{"error":"unexpected"}"#)
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_secret_token",
            retryPolicy: .disabled,
            transport: transport
        )

        #expect(await client.hasBearerToken)
        #expect(try await client.getHealthz().status == .ok)
        #expect(
            try await client.getReadyz()
                == .notReady(
                    Components.Schemas.ErrorModel(detail: "not ready", status: 503, title: "Service Unavailable")
                )
        )

        let alerts = try await client.getAlerts(limit: 10)
        #expect(alerts.states.count == 1)
        #expect(alerts.states.first?.rule_id == "high-latency")
        #expect(alerts.states.first?.state == .firing)

        let recorded = transport.recordedRequests
        #expect(recorded.count == 3)
        #expect(recorded[0].request.headerFields[.authorization] == nil)
        #expect(recorded[1].request.headerFields[.authorization] == nil)
        #expect(recorded[2].request.headerFields[.authorization] == "Bearer obs_dev_secret_token")
        #expect(recorded[2].request.path == "/v1/alerts?limit=10")
    }

    @Test("Supports unauthenticated enrollment claim followed by dynamic bearer token update")
    func supportsMutableBearerTokenLifecycle() async throws {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == "claimEnrollment" {
                return jsonResponse(status: 200, json: #"{"device_id":"dev_1","token":"obs_dev_claimed"}"#)
            }
            return jsonResponse(status: 200, json: #"{"projects":[]}"#)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: nil,
            retryPolicy: .disabled,
            transport: transport
        )

        #expect(await !client.hasBearerToken)

        var claimRequest = HTTPRequest(method: .post, scheme: nil, authority: nil, path: "/v1/enroll/claim")
        claimRequest.headerFields[.contentType] = "application/json"
        let (claimResponse, _) = try await client.sendRaw(
            request: claimRequest,
            body: HTTPBody(Data(#"{"code":"abc","display_name":"iPhone"}"#.utf8)),
            operationID: "claimEnrollment"
        )
        #expect(claimResponse.status == .ok)

        await client.updateBearerToken("  obs_dev_claimed  ")
        #expect(await client.hasBearerToken)
        _ = try await client.listProjects()

        await client.clearBearerToken()
        #expect(await !client.hasBearerToken)
        _ = try await client.listProjects()

        let recorded = transport.recordedRequests
        #expect(recorded.count == 3)
        #expect(recorded[0].request.headerFields[.authorization] == nil)
        #expect(recorded[1].request.headerFields[.authorization] == "Bearer obs_dev_claimed")
        #expect(recorded[2].request.headerFields[.authorization] == nil)
    }

    @Test("Throwing initializer rejects invalid fingerprint string fail-closed")
    func rejectsInvalidPinnedFingerprintInInitializer() {
        #expect(throws: ObserveError.badRequest(statusCode: 400, message: "Invalid pinned certificate fingerprint.")) {
            _ = try ObserveClient(
                baseURL: ObserveTestFixtures.baseURL,
                bearerToken: "obs_dev_token",
                pinnedFingerprintString: "sha256:not-valid-hex"
            )
        }
    }

    @Test("Fingerprint mismatch fails immediately and is never retried")
    func fingerprintMismatchIsNotRetried() async {
        let expected = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
        let actual = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
        let sleepRecorder = SleepRecorder()

        let transport = StubClientTransport { _, _, _ in
            throw ObserveError.fingerprintMismatch(expected: expected, actual: actual)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.5, maxDelay: 4.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        do {
            _ = try await client.getStats()
            Issue.record("Expected fingerprintMismatch")
        } catch let error as ObserveError {
            #expect(error == .fingerprintMismatch(expected: expected, actual: actual))
            #expect(!error.isRetryable)
            #expect(error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)
    }

    @Test("Unauthorized, forbidden, bad request, and not found errors are never retried")
    func nonRetryableStatusCodesStopOnFirstAttempt() async {
        let cases: [NonRetryableStatusCase] = [
            NonRetryableStatusCase(
                status: 401,
                body: #"{"error":"unauthorized"}"#,
                expected: .unauthorized(statusCode: 401, message: "unauthorized")
            ),
            NonRetryableStatusCase(
                status: 403,
                body: #"{"error":"forbidden: missing grant"}"#,
                expected: .unauthorized(statusCode: 403, message: "forbidden: missing grant")
            ),
            NonRetryableStatusCase(
                status: 400,
                body: #"{"error":"invalid query parameter"}"#,
                expected: .badRequest(statusCode: 400, message: "invalid query parameter")
            ),
            NonRetryableStatusCase(
                status: 422,
                body: #"{"error":"unprocessable entity"}"#,
                expected: .badRequest(statusCode: 422, message: "unprocessable entity")
            ),
            NonRetryableStatusCase(
                status: 404,
                body: #"{"error":"issue not found"}"#,
                expected: .notFound(message: "issue not found")
            ),
        ]

        for testCase in cases {
            await assertNonRetryableStatus(testCase)
        }
    }

    @Test("Malformed JSON response surfaces as decodingFailed without retrying")
    func malformedJSONDoesNotRetry() async {
        let sleepRecorder = SleepRecorder()
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: #"{"not_projects":123}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.25, maxDelay: 2.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        do {
            _ = try await client.listProjects()
            Issue.record("Expected decodingFailed error")
        } catch let error as ObserveError {
            if case .decodingFailed = error {
                #expect(!error.isRetryable)
            } else {
                Issue.record("Expected .decodingFailed, got \(error)")
            }
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)
    }

    private func assertNonRetryableStatus(_ testCase: NonRetryableStatusCase) async {
        let sleepRecorder = SleepRecorder()
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: testCase.status, json: testCase.body)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_revoked_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.25, maxDelay: 2.0, jitterFactor: 0),
            transport: transport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        do {
            _ = try await client.getIssue(groupID: "grp-1")
            Issue.record("Expected error for HTTP \(testCase.status)")
        } catch let error as ObserveError {
            #expect(error == testCase.expected)
            #expect(!error.isRetryable)
            #expect(!(error.errorDescription?.contains("obs_dev_revoked_token") ?? false))
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        #expect(transport.attemptCount == 1)
        #expect(sleepRecorder.recorded.isEmpty)
    }

    @Test("Encodes queryMetrics comma-separated and repeated parameters per OpenAPI spec")
    func encodesQueryMetricsParameters() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: ObserveSamplePayloads.metricsJSON)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        let query = Operations.queryMetrics.Input.Query(
            project: "uzir",
            name: "tick.duration",
            step: "1m0s",
            agg: [.p50, .p95],
            _where: ["service=gameserver", "region=us"],
            group_by: ["service", "region"],
            top: 5
        )
        let result = try await client.queryMetrics(query: query)
        #expect(result.name == "tick.duration")
        #expect(result.step == 60_000_000_000)

        let path = try #require(transport.recordedRequests.first?.request.path)
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        let items = components.queryItems ?? []
        #expect(items.first(where: { $0.name == "agg" })?.value == "p50,p95")
        #expect(items.first(where: { $0.name == "group_by" })?.value == "service,region")
        #expect(items.filter { $0.name == "where" }.map(\.value) == ["service=gameserver", "region=us"])
        #expect(items.first(where: { $0.name == "step" })?.value == "1m0s")
        #expect(items.first(where: { $0.name == "top" })?.value == "5")
    }
}

private enum ObserveSamplePayloads {
    static let alertsJSON = """
        {
          "states": [
            {
              "rule_id": "high-latency",
              "state": "firing",
              "severity": "critical",
              "since": "2026-12-07T12:00:00.123456789Z",
              "last_eval": "2026-12-07T12:05:00Z",
              "last_value": 412.5
            }
          ],
          "history": []
        }
        """

    static let metricsJSON = """
        {
          "name": "tick.duration",
          "from": "2026-12-07T11:00:00Z",
          "to": "2026-12-07T12:00:00Z",
          "step": 60000000000,
          "resolution": 60000000000,
          "series": []
        }
        """
}
