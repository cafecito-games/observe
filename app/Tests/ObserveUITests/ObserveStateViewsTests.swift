// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@Suite("ObserveUI Shared State Views")
struct ObserveStateViewsTests {
    private let serverURL = URL(string: "https://observe.lhr:8081")!
    private let expectedFingerprint =
        "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    private let actualFingerprint =
        "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

    @Test("Retryable ObserveErrors map to Retry failure presentation")
    func retryableErrorsOfferRetry() {
        let retryableErrors: [ObserveError] = [
            .unreachable(message: "Connection timed out"),
            .rateLimited(retryAfter: 30, message: "Slow down"),
            .serverError(statusCode: 503, message: "Service unavailable"),
            .cancelled,
        ]

        for error in retryableErrors {
            let presentation = ObserveFailurePresentation(error: error, serverURL: serverURL)
            #expect(presentation.actionKind == .retry)
            #expect(presentation.offersRetry)
            #expect(!presentation.requiresReenrollment)
            #expect(presentation.primaryActionTitle == "Try again")
            #expect(!presentation.title.isEmpty)
            #expect(!presentation.message.isEmpty)
        }
    }

    @Test("Fingerprint mismatch maps to explicit Re-enrol failure presentation without retry")
    func fingerprintMismatchRequiresReenrollment() {
        let error = ObserveError.fingerprintMismatch(
            expected: expectedFingerprint,
            actual: actualFingerprint
        )
        let presentation = ObserveFailurePresentation(error: error, serverURL: serverURL)

        #expect(presentation.actionKind == .reenroll)
        #expect(presentation.requiresReenrollment)
        #expect(!presentation.offersRetry)
        #expect(presentation.primaryActionTitle == "Re-enrol server")
        #expect(presentation.title.localizedCaseInsensitiveContains("certificate"))
        #expect(presentation.detail?.contains("Pinned:") == true)
        #expect(presentation.detail?.contains("Server presented:") == true)
    }

    @Test("Unauthorized authenticated request maps to Re-enrol failure presentation without retry")
    func unauthorizedRequiresReenrollment() {
        let error = ObserveError.unauthorized(statusCode: 401, message: "Device revoked")
        let presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: .authenticatedRequest
        )

        #expect(presentation.actionKind == .reenroll)
        #expect(presentation.requiresReenrollment)
        #expect(!presentation.offersRetry)
        #expect(presentation.primaryActionTitle == "Re-enrol server")
        #expect(presentation.title.localizedCaseInsensitiveContains("revoked"))
    }

    @Test("Non-retryable validation errors hide retry and re-enrolment actions")
    func nonRetryableErrorsOfferNoAction() {
        let nonRetryableErrors: [ObserveError] = [
            .badRequest(statusCode: 400, message: "Invalid query"),
            .notFound(message: "Rule not found"),
            .decodingFailed(message: "Unexpected JSON"),
            .mappingFailed(type: "AlertState", field: "status", reason: "unknown"),
        ]

        for error in nonRetryableErrors {
            let presentation = ObserveFailurePresentation(error: error, serverURL: serverURL)
            #expect(presentation.actionKind == .none)
            #expect(!presentation.offersRetry)
            #expect(!presentation.requiresReenrollment)
            #expect(presentation.primaryActionTitle == nil)
        }
    }

    @Test("Constructs shared loading, empty, and failure views on MainActor")
    @MainActor
    func constructsSharedStateViews() {
        let loadingView = ObserveLoadingView(title: "Loading alerts…", subtitle: "Connecting to prod")
        let emptyView = ObserveEmptyStateView(
            systemImage: "bell",
            title: "All clear",
            subtitle: "No firing alerts right now.",
            actionTitle: "Refresh",
            onAction: {}
        )
        let retryFailureView = ObserveFailureView(
            error: .serverError(statusCode: 502, message: "Bad gateway"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        let reenrollFailureView = ObserveFailureView(
            error: .fingerprintMismatch(expected: expectedFingerprint, actual: actualFingerprint),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )

        #expect(loadingView.title == "Loading alerts…")
        #expect(loadingView.subtitle == "Connecting to prod")
        #expect(emptyView.title == "All clear")
        #expect(emptyView.actionTitle == "Refresh")
        #expect(retryFailureView.presentation.offersRetry)
        #expect(reenrollFailureView.presentation.requiresReenrollment)
    }
}
