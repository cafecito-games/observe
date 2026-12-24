// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("ObserveErrorGuidance")
struct ObserveErrorGuidanceTests {
    private static let sampleServerURL = URL(string: "https://observe.lhr:8081")!

    @Test("LiveEnrollmentClientFactory disables automatic retries for single-use claim requests")
    func liveEnrollmentClientFactoryDisablesRetries() async {
        let factory = LiveEnrollmentClientFactory()
        let fingerprint = CertificateFingerprint(
            rawValue: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        )
        let client = factory.makeClient(serverURL: Self.sampleServerURL, pinnedFingerprint: fingerprint)
        defer {
            Task {
                await client.invalidate()
            }
        }
        #expect(LiveEnrollmentClientFactory.claimRetryPolicy == .disabled)
        #expect(client.retryPolicy == .disabled)
        #expect(client.retryPolicy.maxRetries == 0)
        #expect(client.baseURL == Self.sampleServerURL)
        #expect(client.pinnedFingerprint == fingerprint)
    }

    @Test("Fingerprint mismatch explicitly prompts re-enrolment on both claim and later requests")
    func fingerprintMismatchPromptsReenrollment() {
        let error = ObserveError.fingerprintMismatch(
            expected: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
            actual: "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
        )

        for context in [ObserveErrorContext.authenticatedRequest, .enrollmentClaim] {
            let guidance = error.presentationGuidance(serverURL: Self.sampleServerURL, context: context)
            #expect(guidance.requiresReenrollment)
            #expect(!guidance.isRetryable)
            #expect(guidance.title.localizedCaseInsensitiveContains("re-enrol"))
            #expect(guidance.message.localizedCaseInsensitiveContains("re-enrol"))
            #expect(guidance.message.contains("observe.lhr:8081"))
            #expect(guidance.detail?.contains("sha256:01234567…") == true)
            #expect(guidance.detail?.contains("sha256:fedcba98…") == true)
            if case .reenrollmentRequired(.fingerprintMismatch) = guidance.kind {
                // Expected
            } else {
                Issue.record("Expected fingerprintMismatch re-enrolment guidance, got \(guidance.kind)")
            }
        }
    }

    @Test("Unauthorized maps to generate-a-new-one during claim and re-enrol during later requests")
    func unauthorizedGuidanceByContext() {
        let error = ObserveError.unauthorized(statusCode: 401, message: "invalid or expired enrollment code")

        let claimGuidance = error.presentationGuidance(
            serverURL: Self.sampleServerURL,
            context: .enrollmentClaim
        )
        #expect(claimGuidance.kind == .invalidEnrollmentCode)
        #expect(claimGuidance.message == "This code is no longer valid — generate a new one.")
        #expect(!claimGuidance.requiresReenrollment)
        #expect(!claimGuidance.isRetryable)

        let laterRequestGuidance = error.presentationGuidance(
            serverURL: Self.sampleServerURL,
            context: .authenticatedRequest
        )
        #expect(laterRequestGuidance.kind == .reenrollmentRequired(.tokenUnauthorized))
        #expect(laterRequestGuidance.requiresReenrollment)
        #expect(laterRequestGuidance.message.localizedCaseInsensitiveContains("re-enrol"))
        #expect(error.requiresReenrollment)
        #expect(!error.isForbidden)
    }

    @Test("HTTP 403 Forbidden reports permission required without claiming device revocation")
    func forbiddenGuidanceDoesNotClaimRevocation() {
        let error = ObserveError.unauthorized(statusCode: 403, message: "forbidden: missing required device grant")

        #expect(!error.requiresReenrollment)
        #expect(!error.isRetryable)
        #expect(error.isForbidden)
        #expect(error.errorDescription == "Forbidden (403): forbidden: missing required device grant")

        let guidance = error.presentationGuidance(
            serverURL: Self.sampleServerURL,
            context: .authenticatedRequest
        )
        #expect(guidance.kind == .validationFailure)
        #expect(guidance.title == "Permission required")
        #expect(!guidance.requiresReenrollment)
        #expect(!guidance.isRetryable)
        #expect(!guidance.title.localizedCaseInsensitiveContains("revoked"))
        #expect(!guidance.message.localizedCaseInsensitiveContains("revoked"))
        #expect(guidance.message.contains("observe.lhr:8081"))
        #expect(guidance.detail == "forbidden: missing required device grant")

        let defaultForbidden = ObserveError.unauthorized(statusCode: 403, message: nil)
        #expect(
            defaultForbidden.errorDescription
                == "Forbidden (403): this device does not have permission for this action."
        )
    }

    @Test("Unreachable server names the unreachable host and explains network or --advertise-url cause")
    func unreachableGuidanceNamesHostAndCause() {
        let error = ObserveError.unreachable(message: "Could not connect to the server.")
        let guidance = error.presentationGuidance(
            serverURL: Self.sampleServerURL,
            context: .enrollmentClaim
        )

        #expect(guidance.kind == .unreachableServer(hostDisplay: "observe.lhr:8081"))
        #expect(guidance.title.contains("observe.lhr:8081"))
        #expect(guidance.message.contains("observe.lhr:8081"))
        #expect(guidance.message.contains("--advertise-url"))
        #expect(guidance.message.localizedCaseInsensitiveContains("network"))
        #expect(guidance.isRetryable)
        #expect(!guidance.requiresReenrollment)
    }

    @Test("HTTP 404, 405, and 501 are classified as unsupported endpoints without retry or revocation")
    func unsupportedEndpointClassificationAndGuidance() {
        let unsupportedErrors: [ObserveError] = [
            ObserveError.fromHTTPStatus(404, message: "not found"),
            ObserveError.fromHTTPStatus(405, message: "method not allowed"),
            ObserveError.fromHTTPStatus(501, message: "not implemented"),
        ]

        for error in unsupportedErrors {
            #expect(error.isUnsupportedEndpoint)
            #expect(!error.isRetryable)
            #expect(!error.requiresReenrollment)
            #expect(!error.isForbidden)

            let guidance = error.presentationGuidance(
                serverURL: Self.sampleServerURL,
                context: .authenticatedRequest
            )
            #expect(guidance.kind == .validationFailure)
            #expect(!guidance.isRetryable)
            #expect(!guidance.requiresReenrollment)
        }

        let otherErrors: [ObserveError] = [
            .badRequest(statusCode: 400, message: "invalid"),
            .unauthorized(statusCode: 401, message: "revoked"),
            .unauthorized(statusCode: 403, message: "forbidden"),
            .badRequest(statusCode: 413, message: "too large"),
            .badRequest(statusCode: 415, message: "unsupported media type"),
            .badRequest(statusCode: 422, message: "unprocessable"),
            .rateLimited(retryAfter: 5, message: "slow down"),
            .serverError(statusCode: 500, message: "internal"),
            .serverError(statusCode: 503, message: "unavailable"),
            .unreachable(message: "offline"),
            .cancelled,
        ]
        for error in otherErrors {
            #expect(!error.isUnsupportedEndpoint)
        }
        #expect(ObserveError.serverError(statusCode: 500, message: "internal").isRetryable)
        #expect(ObserveError.serverError(statusCode: 503, message: "unavailable").isRetryable)
    }

    @Test("HTTP 404 guidance distinguishes resource-not-found details from missing endpoints")
    func notFoundGuidanceDistinguishesResourceFromEndpoint() {
        let resourceDetails = [
            "trace not found",
            "issue not found",
            "dashboard not found",
            "Rule not found",
        ]
        for detail in resourceDetails {
            let error = ObserveError.notFound(message: detail)
            let guidance = error.presentationGuidance(
                serverURL: Self.sampleServerURL,
                context: .authenticatedRequest
            )
            #expect(guidance.kind == .validationFailure)
            #expect(guidance.title == "Not found")
            #expect(guidance.message == detail)
            #expect(!guidance.isRetryable)
            #expect(!guidance.requiresReenrollment)
        }

        let endpointDetails: [(String?, String)] = [
            (nil, "The server does not expose this endpoint."),
            ("   ", "The server does not expose this endpoint."),
            ("not found", "not found"),
            ("404 page not found", "404 page not found"),
            ("Route not found", "Route not found"),
            ("POST /v1/metrics/batch endpoint not found", "POST /v1/metrics/batch endpoint not found"),
        ]
        for (detail, expectedMessage) in endpointDetails {
            let error = ObserveError.notFound(message: detail)
            let guidance = error.presentationGuidance(
                serverURL: Self.sampleServerURL,
                context: .authenticatedRequest
            )
            #expect(guidance.kind == .validationFailure)
            #expect(guidance.title == "Endpoint not found")
            #expect(guidance.message == expectedMessage)
            #expect(!guidance.isRetryable)
            #expect(!guidance.requiresReenrollment)
        }
    }
}
