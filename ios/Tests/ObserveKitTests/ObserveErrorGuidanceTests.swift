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
}
