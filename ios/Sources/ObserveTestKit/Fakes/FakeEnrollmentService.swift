// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``EnrollmentService`` supporting fixture claims, arbitrary
/// ``ObserveError`` failures (such as expired/reused codes or certificate fingerprint mismatches),
/// controllable delays, and claim request recording.
public final class FakeEnrollmentService: EnrollmentService, Sendable {
    public struct ClaimRequest: Sendable, Hashable {
        public let code: String
        public let displayName: String

        public init(code: String, displayName: String) {
            self.code = code
            self.displayName = displayName
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
    }

    private let claimStub: FakeEndpointStub<ClaimRequest, EnrollmentClaim>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        response: FakeResponse<EnrollmentClaim> = .failure(
            .unauthorized(statusCode: 401, message: "invalid or expired enrollment code")
        ),
        delay: FakeDelay = .none
    ) {
        self.claimStub = FakeEndpointStub(defaultResponse: response)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with the real server-captured populated enrollment claim fixture.
    public static func populated(delay: FakeDelay = .none) throws -> FakeEnrollmentService {
        FakeEnrollmentService(
            response: .success(try ObserveContractFixtures.populatedEnrollmentClaim()),
            delay: delay
        )
    }

    /// Creates a fake returning an empty-grants claim (useful for testing minimal/empty enrollment states).
    public static func empty(delay: FakeDelay = .none) -> FakeEnrollmentService {
        FakeEnrollmentService(
            response: .success(
                EnrollmentClaim(
                    deviceID: "",
                    displayName: "",
                    token: "",
                    grants: [],
                    createdAt: Date(timeIntervalSince1970: 0)
                )
            ),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` on every claim attempt.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeEnrollmentService {
        FakeEnrollmentService(response: .failure(error), delay: delay)
    }

    public var claimEnrollmentCallCount: Int { claimStub.callCount }
    public var recordedClaims: [ClaimRequest] { claimStub.recordedInputs }

    public func setResponse(_ response: FakeResponse<EnrollmentClaim>) {
        claimStub.setDefaultResponse(response)
    }

    public func enqueueResponse(_ response: FakeResponse<EnrollmentClaim>) {
        claimStub.enqueueResponse(response)
    }

    public func setHandler(_ handler: (@Sendable (ClaimRequest) async throws -> EnrollmentClaim)?) {
        claimStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        claimStub.resetRecordedCalls()
    }

    public func claimEnrollment(code: String, displayName: String) async throws -> EnrollmentClaim {
        let delay = serviceState.withLock { $0.delay }
        return try await claimStub.execute(
            ClaimRequest(code: code, displayName: displayName),
            fallbackDelay: delay
        )
    }
}
