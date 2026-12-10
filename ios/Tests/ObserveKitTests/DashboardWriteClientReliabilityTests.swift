// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("Dashboard Write Client Reliability and Security")
struct DashboardWriteClientReliabilityTests {
    @Test("Dry-run retries transient failures while publish and delete never replay")
    func dryRunRetriesButMutatingWritesNeverReplay() async throws {
        let sleepRecorder = SleepRecorder()
        let attempts = LockedValue(0)
        let dryRunTransport = StubClientTransport { _, _, _ in
            let attempt = attempts.withLock { count -> Int in
                count += 1
                return count
            }
            if attempt == 1 { throw URLError(.timedOut) }
            if attempt == 2 { return jsonResponse(status: 503, json: #"{"detail":"busy"}"#) }
            return DashboardWriteTestFixtures.binaryJSONResponse(
                status: 200,
                data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 2, dryRun: true)
            )
        }
        let policy = ObserveRetryPolicy(maxRetries: 3, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0)
        let dryRunClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: policy,
            transport: dryRunTransport,
            sleep: { sleepRecorder.record($0) }
        )

        let preview = try await dryRunClient.dryRunDashboard(
            name: "checkout-health",
            revision: 1,
            document: DashboardWriteTestFixtures.validDocumentJSON
        )
        #expect(preview.isDryRun && dryRunTransport.attemptCount == 3)
        #expect(dryRunTransport.recordedRequests[0].bodyData == dryRunTransport.recordedRequests[2].bodyData)

        let timeoutTransport = StubClientTransport { _, _, _ in throw URLError(.timedOut) }
        let mutatingClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: policy,
            transport: timeoutTransport,
            sleep: { sleepRecorder.record($0) }
        )
        await expectIndeterminateOutcome {
            _ = try await mutatingClient.publishDashboard(
                name: "checkout-health",
                revision: 1,
                document: DashboardWriteTestFixtures.validDocumentJSON
            )
        }
        await expectIndeterminateOutcome {
            _ = try await mutatingClient.deleteDashboard(name: "checkout-health")
        }
        #expect(timeoutTransport.attemptCount == 2)
    }

    @Test("Rejects unexpected 2xx shapes, dry_run mismatch, deleted:false, and oversized success bodies")
    func rejectsMalformedAndUnexpectedSuccessResponses() async {
        let mode = LockedValue<String>("deleted-false")
        let transport = StubClientTransport { _, _, _ in
            Self.malformedResponse(for: mode.withLock { $0 })
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: .disabled,
            transport: transport
        )
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        for deleteCase in ["deleted-false", "delete-204"] {
            mode.withLock { $0 = deleteCase }
            await DashboardWriteTestFixtures.expectDecodingFailed {
                _ = try await client.deleteDashboard(name: "checkout-health")
            }
        }
        mode.withLock { $0 = "put-201" }
        await DashboardWriteTestFixtures.expectDecodingFailed {
            _ = try await client.publishDashboard(name: "checkout-health", revision: nil, document: doc)
        }
        mode.withLock { $0 = "put-dry-run-mismatch" }
        await DashboardWriteTestFixtures.expectDecodingFailed {
            _ = try await client.dryRunDashboard(name: "checkout-health", revision: nil, document: doc)
        }
        mode.withLock { $0 = "put-oversized" }
        await DashboardWriteTestFixtures.expectDecodingFailed {
            _ = try await client.publishDashboard(
                name: "checkout-health",
                revision: nil,
                document: doc,
                maxResponseBytes: 128
            )
        }
    }

    @Test("Preserves auth, TLS pinning, and cancellation classification on dashboard writes")
    func preservesAuthPinningAndCancellationOnWrites() async {
        let doc = DashboardWriteTestFixtures.validDocumentJSON
        let authClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "revoked",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                jsonResponse(status: 401, json: #"{"detail":"token revoked"}"#)
            }
        )
        await expectReenrollmentRequired(.unauthorized(statusCode: 401, message: "token revoked")) {
            _ = try await authClient.publishDashboard(name: "checkout-health", revision: nil, document: doc)
        }

        let pinClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "valid",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                throw ObserveError.fingerprintMismatch(expected: "aa:bb", actual: "cc:dd")
            }
        )
        await expectReenrollmentRequired(.fingerprintMismatch(expected: "aa:bb", actual: "cc:dd")) {
            _ = try await pinClient.deleteDashboard(name: "checkout-health")
        }

        let gate = FakeSuspensionGate()
        let slowClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "valid",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                try await gate.wait()
                return DashboardWriteTestFixtures.binaryJSONResponse(
                    status: 200,
                    data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 2, dryRun: false)
                )
            }
        )
        let task = Task {
            try await slowClient.publishDashboard(name: "checkout-health", revision: 1, document: doc)
        }
        await gate.waitUntilArrivals(atLeast: 1)
        task.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await task.value
        }
    }

    private static func malformedResponse(for mode: String) -> (HTTPResponse, HTTPBody?) {
        switch mode {
        case "deleted-false":
            return jsonResponse(status: 200, json: #"{"name":"checkout-health","deleted":false}"#)
        case "delete-204":
            return (HTTPResponse(status: .noContent), nil)
        case "put-201":
            return DashboardWriteTestFixtures.binaryJSONResponse(
                status: 201,
                data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 1, dryRun: false)
            )
        case "put-dry-run-mismatch":
            return DashboardWriteTestFixtures.binaryJSONResponse(
                status: 200,
                data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 1, dryRun: false)
            )
        default:
            return DashboardWriteTestFixtures.binaryJSONResponse(
                status: 200,
                data: Data(repeating: UInt8(ascii: " "), count: 1_024)
            )
        }
    }

    private func expectIndeterminateOutcome(_ operation: () async throws -> Void) async {
        do {
            try await operation()
            Issue.record("Expected indeterminateWriteOutcome")
        } catch let error as ObserveError {
            #expect(error.isIndeterminateWriteOutcome && !error.isRetryable && !error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error \(error)")
        }
    }

    private func expectReenrollmentRequired(
        _ expected: ObserveError,
        operation: () async throws -> Void
    ) async {
        do {
            try await operation()
            Issue.record("Expected \(expected)")
        } catch let error as ObserveError {
            #expect(error == expected && error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error \(error)")
        }
    }
}
