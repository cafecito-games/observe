// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``PushRegistrationService`` supporting arbitrary responses,
/// ``ObserveError`` failures, controllable delays, and full recording of token registrations and clears.
public final class FakePushRegistrationService: PushRegistrationService, Sendable {
    public struct RegisterRequest: Sendable, Hashable {
        public let token: String
        public let environment: PushEnvironment
        public let platform: PushPlatform

        public init(token: String, environment: PushEnvironment, platform: PushPlatform = .current) {
            self.token = token
            self.environment = environment
            self.platform = platform
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
    }

    private let registerStub: FakeEndpointStub<RegisterRequest, DevicePushRegistrationStatus>
    private let clearStub: FakeEndpointStub<Void, DevicePushRegistrationStatus>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        deviceID: String = "dev_fake_ios",
        registerResponse: FakeResponse<DevicePushRegistrationStatus>? = nil,
        clearResponse: FakeResponse<DevicePushRegistrationStatus>? = nil,
        delay: FakeDelay = .none
    ) {
        let defaultRegister =
            registerResponse
            ?? .success(
                DevicePushRegistrationStatus(
                    deviceID: deviceID,
                    isRegistered: true,
                    environment: .production
                )
            )
        let defaultClear =
            clearResponse
            ?? .success(
                DevicePushRegistrationStatus(
                    deviceID: deviceID,
                    isRegistered: false,
                    environment: nil
                )
            )
        self.registerStub = FakeEndpointStub(defaultResponse: defaultRegister)
        self.clearStub = FakeEndpointStub(defaultResponse: defaultClear)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))

        if registerResponse == nil {
            self.registerStub.setHandler { request in
                DevicePushRegistrationStatus(
                    deviceID: deviceID,
                    isRegistered: true,
                    environment: request.environment
                )
            }
        }
    }

    /// Creates a fake returning successful registration/clear acknowledgements for `deviceID`.
    public static func succeeding(
        deviceID: String = "dev_fake_ios",
        delay: FakeDelay = .none
    ) -> FakePushRegistrationService {
        FakePushRegistrationService(deviceID: deviceID, delay: delay)
    }

    /// Creates a fake configured to throw `error` on both register and clear requests.
    public static func failing(
        with error: ObserveError,
        delay: FakeDelay = .none
    ) -> FakePushRegistrationService {
        FakePushRegistrationService(
            registerResponse: .failure(error),
            clearResponse: .failure(error),
            delay: delay
        )
    }

    public var registerPushTokenCallCount: Int { registerStub.callCount }
    public var recordedRegisterRequests: [RegisterRequest] { registerStub.recordedInputs }
    public var clearPushTokenCallCount: Int { clearStub.callCount }

    public func setRegisterResponse(_ response: FakeResponse<DevicePushRegistrationStatus>) {
        registerStub.setHandler(nil)
        registerStub.setDefaultResponse(response)
    }

    public func enqueueRegisterResponse(_ response: FakeResponse<DevicePushRegistrationStatus>) {
        registerStub.enqueueResponse(response)
    }

    public func setRegisterHandler(
        _ handler: (@Sendable (RegisterRequest) async throws -> DevicePushRegistrationStatus)?
    ) {
        registerStub.setHandler(handler)
    }

    public func setClearResponse(_ response: FakeResponse<DevicePushRegistrationStatus>) {
        clearStub.setHandler(nil)
        clearStub.setDefaultResponse(response)
    }

    public func enqueueClearResponse(_ response: FakeResponse<DevicePushRegistrationStatus>) {
        clearStub.enqueueResponse(response)
    }

    public func setClearHandler(
        _ handler: (@Sendable () async throws -> DevicePushRegistrationStatus)?
    ) {
        if let handler {
            clearStub.setHandler { _ in try await handler() }
        } else {
            clearStub.setHandler(nil)
        }
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        registerStub.resetRecordedCalls()
        clearStub.resetRecordedCalls()
    }

    public func registerPushToken(
        _ token: String,
        environment: PushEnvironment,
        platform: PushPlatform = .current
    ) async throws -> DevicePushRegistrationStatus {
        let delay = serviceState.withLock { $0.delay }
        return try await registerStub.execute(
            RegisterRequest(token: token, environment: environment, platform: platform),
            fallbackDelay: delay
        )
    }

    public func clearPushToken() async throws -> DevicePushRegistrationStatus {
        let delay = serviceState.withLock { $0.delay }
        return try await clearStub.execute((), fallbackDelay: delay)
    }
}
