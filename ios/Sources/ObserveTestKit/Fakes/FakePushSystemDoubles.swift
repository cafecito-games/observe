// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import UserNotifications

/// Deterministic `Sendable` fake for ``PushNotificationCenterProviding`` enabling unit tests
/// to control authorization status, prompt outcomes, and status changes without touching iOS system APIs.
public final class FakePushNotificationCenter: PushNotificationCenterProviding, @unchecked Sendable {
    private let lock = NSLock()
    private var status: PushAuthorizationStatus
    private var grantOnRequest: Bool
    private var requestError: (any Error)?
    private var statusChecks: Int = 0
    private var requestedOptions: [UNAuthorizationOptions] = []

    public init(
        initialStatus: PushAuthorizationStatus = .notDetermined,
        grantOnRequest: Bool = true
    ) {
        self.status = initialStatus
        self.grantOnRequest = grantOnRequest
    }

    public var currentStatus: PushAuthorizationStatus {
        lock.withLock { status }
    }

    public var statusCheckCount: Int {
        lock.withLock { statusChecks }
    }

    public var requestAuthorizationCallCount: Int {
        lock.withLock { requestedOptions.count }
    }

    public var recordedRequestedOptions: [UNAuthorizationOptions] {
        lock.withLock { requestedOptions }
    }

    public func setStatus(_ newStatus: PushAuthorizationStatus) {
        lock.withLock { status = newStatus }
    }

    public func setGrantOnRequest(_ shouldGrant: Bool) {
        lock.withLock { grantOnRequest = shouldGrant }
    }

    public func setRequestError(_ error: (any Error)?) {
        lock.withLock { requestError = error }
    }

    public func authorizationStatus() async -> PushAuthorizationStatus {
        lock.withLock {
            statusChecks += 1
            return status
        }
    }

    public func requestAuthorization(options: UNAuthorizationOptions) async throws -> Bool {
        let outcome: Result<Bool, any Error> = lock.withLock {
            requestedOptions.append(options)
            if let error = requestError {
                return .failure(error)
            }
            status = grantOnRequest ? .authorized : .denied
            return .success(grantOnRequest)
        }
        return try outcome.get()
    }
}

/// Deterministic fake for ``RemoteNotificationRegistering`` recording APNs registration calls
/// and Settings deep-link invocations without touching `UIApplication.shared`.
public final class FakeRemoteNotificationRegistrar: RemoteNotificationRegistering, @unchecked Sendable {
    private let lock = NSLock()
    private var registerCalls: Int = 0
    private var unregisterCalls: Int = 0
    private var openSettingsCalls: Int = 0
    private let openSettingsResult: Bool
    private let onRegister: (@MainActor () -> Void)?

    public init(
        openSettingsResult: Bool = true,
        onRegister: (@MainActor () -> Void)? = nil
    ) {
        self.openSettingsResult = openSettingsResult
        self.onRegister = onRegister
    }

    public var registerCallCount: Int {
        lock.withLock { registerCalls }
    }

    public var unregisterCallCount: Int {
        lock.withLock { unregisterCalls }
    }

    public var openSettingsCallCount: Int {
        lock.withLock { openSettingsCalls }
    }

    @MainActor
    public func registerForRemoteNotifications() {
        lock.withLock { registerCalls += 1 }
        onRegister?()
    }

    @MainActor
    public func unregisterForRemoteNotifications() {
        lock.withLock { unregisterCalls += 1 }
    }

    @MainActor
    public func openNotificationSettings() async -> Bool {
        lock.withLock {
            openSettingsCalls += 1
            return openSettingsResult
        }
    }
}
