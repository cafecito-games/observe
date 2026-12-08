// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Recording ``EnrollmentClientFactory`` fake that captures the server URL and pinned certificate
/// fingerprint requested for each enrolment claim attempt.
public final class FakeEnrollmentClientFactory: EnrollmentClientFactory, Sendable {
    public struct Target: Sendable, Hashable {
        public let serverURL: URL
        public let pinnedFingerprint: CertificateFingerprint?

        public init(serverURL: URL, pinnedFingerprint: CertificateFingerprint?) {
            self.serverURL = serverURL
            self.pinnedFingerprint = pinnedFingerprint
        }
    }

    private struct FactoryState: Sendable {
        var recordedTargets: [Target] = []
        var builder: @Sendable (URL, CertificateFingerprint?) -> any EnrollmentService
    }

    private let state: OSAllocatedUnfairLock<FactoryState>

    public init(service: any EnrollmentService) {
        self.state = OSAllocatedUnfairLock(
            initialState: FactoryState { _, _ in service }
        )
    }

    public init(builder: @escaping @Sendable (URL, CertificateFingerprint?) -> any EnrollmentService) {
        self.state = OSAllocatedUnfairLock(
            initialState: FactoryState(builder: builder)
        )
    }

    public var recordedTargets: [Target] {
        state.withLock { $0.recordedTargets }
    }

    public func setService(_ service: any EnrollmentService) {
        state.withLock { $0.builder = { _, _ in service } }
    }

    public func setBuilder(_ builder: @escaping @Sendable (URL, CertificateFingerprint?) -> any EnrollmentService) {
        state.withLock { $0.builder = builder }
    }

    public func makeEnrollmentService(
        serverURL: URL,
        pinnedFingerprint: CertificateFingerprint?
    ) -> any EnrollmentService {
        let builder = state.withLock { current -> @Sendable (URL, CertificateFingerprint?) -> any EnrollmentService in
            current.recordedTargets.append(Target(serverURL: serverURL, pinnedFingerprint: pinnedFingerprint))
            return current.builder
        }
        return builder(serverURL, pinnedFingerprint)
    }
}
