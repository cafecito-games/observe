// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Factory producing a server-scoped ``EnrollmentService`` pinned to the scanned server URL
/// and optional TLS certificate fingerprint.
public protocol EnrollmentClientFactory: Sendable {
    func makeEnrollmentService(
        serverURL: URL,
        pinnedFingerprint: CertificateFingerprint?
    ) -> any EnrollmentService
}

/// Production ``EnrollmentClientFactory`` that creates an ephemeral pinned ``ObserveClient`` per
/// claim attempt with automatic retries disabled (because `POST /v1/enroll/claim` consumes a
/// single-use code and is non-idempotent) and invalidates its underlying `URLSession` as soon as
/// the claim finishes.
public struct LiveEnrollmentClientFactory: EnrollmentClientFactory, Sendable {
    /// Non-idempotent single-use enrolment claims must never be retried automatically.
    public static let claimRetryPolicy: ObserveRetryPolicy = .disabled

    private let requestTimeout: TimeInterval
    private let resourceTimeout: TimeInterval

    public init(
        requestTimeout: TimeInterval = 30,
        resourceTimeout: TimeInterval = 60
    ) {
        self.requestTimeout = requestTimeout
        self.resourceTimeout = resourceTimeout
    }

    public func makeEnrollmentService(
        serverURL: URL,
        pinnedFingerprint: CertificateFingerprint?
    ) -> any EnrollmentService {
        EphemeralLiveEnrollmentService(
            serverURL: serverURL,
            pinnedFingerprint: pinnedFingerprint,
            requestTimeout: requestTimeout,
            resourceTimeout: resourceTimeout
        )
    }

    internal func makeClient(
        serverURL: URL,
        pinnedFingerprint: CertificateFingerprint?
    ) -> ObserveClient {
        ObserveClient(
            baseURL: serverURL,
            bearerToken: nil,
            pinnedFingerprint: pinnedFingerprint,
            retryPolicy: Self.claimRetryPolicy,
            requestTimeout: requestTimeout,
            resourceTimeout: resourceTimeout
        )
    }
}

private struct EphemeralLiveEnrollmentService: EnrollmentService, Sendable {
    let serverURL: URL
    let pinnedFingerprint: CertificateFingerprint?
    let requestTimeout: TimeInterval
    let resourceTimeout: TimeInterval

    func claimEnrollment(code: String, displayName: String) async throws -> EnrollmentClaim {
        let client = ObserveClient(
            baseURL: serverURL,
            bearerToken: nil,
            pinnedFingerprint: pinnedFingerprint,
            retryPolicy: LiveEnrollmentClientFactory.claimRetryPolicy,
            requestTimeout: requestTimeout,
            resourceTimeout: resourceTimeout
        )
        defer {
            Task {
                await client.invalidate()
            }
        }
        return try await client.claimEnrollment(code: code, displayName: displayName)
    }
}
