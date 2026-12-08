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
/// claim attempt and invalidates its underlying `URLSession` as soon as the claim finishes.
public struct LiveEnrollmentClientFactory: EnrollmentClientFactory, Sendable {
    private let retryPolicy: ObserveRetryPolicy
    private let requestTimeout: TimeInterval
    private let resourceTimeout: TimeInterval

    public init(
        retryPolicy: ObserveRetryPolicy = .default,
        requestTimeout: TimeInterval = 30,
        resourceTimeout: TimeInterval = 60
    ) {
        self.retryPolicy = retryPolicy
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
            retryPolicy: retryPolicy,
            requestTimeout: requestTimeout,
            resourceTimeout: resourceTimeout
        )
    }
}

private struct EphemeralLiveEnrollmentService: EnrollmentService, Sendable {
    let serverURL: URL
    let pinnedFingerprint: CertificateFingerprint?
    let retryPolicy: ObserveRetryPolicy
    let requestTimeout: TimeInterval
    let resourceTimeout: TimeInterval

    func claimEnrollment(code: String, displayName: String) async throws -> EnrollmentClaim {
        let client = ObserveClient(
            baseURL: serverURL,
            bearerToken: nil,
            pinnedFingerprint: pinnedFingerprint,
            retryPolicy: retryPolicy,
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
