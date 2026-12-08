// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension PushNotificationCoordinator {
    /// Handles an APNs device token delivered by `UIApplicationDelegate`, converting it to lowercase
    /// hex and posting to `POST /v1/devices/push` on first registration or token rotation.
    public func handleDeviceToken(_ tokenData: Data) async {
        let hexToken = PushTokenFormatter.hexString(from: tokenData)
        guard !hexToken.isEmpty else {
            return
        }
        latestDeviceTokenHex = hexToken
        lastErrorMessage = nil

        let status = await notificationCenter.authorizationStatus()
        authorizationStatus = status
        hasCheckedAuthorization = true

        guard let activeTarget = activeServerProvider?() else {
            return
        }
        updateLocalState(for: activeTarget.profile)

        if status == .denied {
            await clearTokensForPermissionWithdrawal()
            return
        }

        guard status.isAuthorizedForAlerts, Self.supportsAlertPush(activeTarget.profile) else {
            return
        }

        await registerTokenIfNeeded(
            hexToken,
            on: activeTarget.profile,
            pushService: activeTarget.services.push
        )
    }

    /// Synchronizes push token registration after switching the active enrolled server.
    public func handleActiveServerChanged(
        profile: ServerProfileSnapshot,
        services: ObserveServiceContainer
    ) async {
        updateLocalState(for: profile)

        let status = await notificationCenter.authorizationStatus()
        authorizationStatus = status
        hasCheckedAuthorization = true

        switch status {
        case .authorized,
            .provisional,
            .ephemeral:
            guard Self.supportsAlertPush(profile) else {
                return
            }
            if let tokenHex = latestDeviceTokenHex {
                await registerTokenIfNeeded(tokenHex, on: profile, pushService: services.push)
            } else {
                remoteRegistrar.registerForRemoteNotifications()
            }
        case .denied:
            await clearTokensForPermissionWithdrawal()
        case .notDetermined:
            break
        }
    }

    internal func registerTokenIfNeeded(
        _ hexToken: String,
        on profile: ServerProfileSnapshot,
        pushService: any PushRegistrationService
    ) async {
        let digest = PushTokenDigest.sha256Hex(of: hexToken)
        if let existing = stateStore.record(for: profile.id) {
            if isMatchingRegistration(existing, digest: digest, deviceID: profile.deviceID) {
                isRegisteredOnActiveServer = true
                activeRegistrationEnvironment = existing.environment
                return
            }
        }

        isSyncingRegistration = true
        defer { isSyncingRegistration = false }

        do {
            let result = try await pushService.registerPushToken(hexToken, environment: environment)
            applyRegistrationResult(result, digest: digest, profile: profile)
        } catch {
            handlePushServiceError(error, serverID: profile.id)
        }
    }

    internal func clearTokensForPermissionWithdrawal() async {
        let recorded = stateStore.allRecords()
        guard !recorded.isEmpty else {
            refreshLocalRegistrationSnapshot()
            return
        }

        isSyncingRegistration = true
        defer { isSyncingRegistration = false }

        var clearedAny = false
        var firstErrorMessage: String?
        let activeTarget = activeServerProvider?()

        if let activeTarget, recorded[activeTarget.profile.id] != nil {
            let outcome = await clearToken(
                forServerID: activeTarget.profile.id,
                pushService: activeTarget.services.push
            )
            clearedAny = clearedAny || outcome.cleared
            firstErrorMessage = firstErrorMessage ?? outcome.errorMessage
        }

        let otherProfiles = (enrolledServersProvider?() ?? []).filter { profile in
            profile.id != activeTarget?.profile.id && recorded[profile.id] != nil
        }

        for profile in otherProfiles {
            guard let handle = transientPushServiceProvider?(profile) else {
                continue
            }
            let outcome = await clearToken(forServerID: profile.id, pushService: handle.service)
            await handle.teardown()
            clearedAny = clearedAny || outcome.cleared
            firstErrorMessage = firstErrorMessage ?? outcome.errorMessage
        }

        lastErrorMessage = firstErrorMessage
        if clearedAny {
            lastClearedForWithdrawal = true
            remoteRegistrar.unregisterForRemoteNotifications()
        }
        refreshLocalRegistrationSnapshot()
    }

    internal func updateLocalState(for profile: ServerProfileSnapshot) {
        activeServerSupportsPush = Self.supportsAlertPush(profile)
        if let record = stateStore.record(for: profile.id), record.deviceID == profile.deviceID {
            isRegisteredOnActiveServer = true
            activeRegistrationEnvironment = record.environment
        } else {
            isRegisteredOnActiveServer = false
            activeRegistrationEnvironment = nil
        }
    }

    internal func refreshLocalRegistrationSnapshot() {
        guard let activeProfile = activeServerProvider?()?.profile else {
            activeServerSupportsPush = true
            isRegisteredOnActiveServer = false
            activeRegistrationEnvironment = nil
            return
        }
        updateLocalState(for: activeProfile)
    }

    internal static func supportsAlertPush(_ profile: ServerProfileSnapshot) -> Bool {
        profile.grants.isEmpty || profile.grants.contains(.alertPush)
    }

    private func isMatchingRegistration(
        _ record: PushRegistrationRecord,
        digest: String,
        deviceID: String
    ) -> Bool {
        record.tokenDigest == digest
            && record.environment == environment
            && record.deviceID == deviceID
    }

    private func applyRegistrationResult(
        _ result: DevicePushRegistrationStatus,
        digest: String,
        profile: ServerProfileSnapshot
    ) {
        if result.isRegistered {
            let effectiveEnvironment = result.environment ?? environment
            let record = PushRegistrationRecord(
                tokenDigest: digest,
                environment: effectiveEnvironment,
                deviceID: profile.deviceID,
                registeredAt: clock()
            )
            stateStore.saveRecord(record, for: profile.id)
            lastErrorMessage = nil
            lastClearedForWithdrawal = false
            if activeServerProvider?()?.profile.id == profile.id {
                isRegisteredOnActiveServer = true
                activeRegistrationEnvironment = effectiveEnvironment
            }
        } else {
            stateStore.removeRecord(for: profile.id)
            if activeServerProvider?()?.profile.id == profile.id {
                isRegisteredOnActiveServer = false
                activeRegistrationEnvironment = nil
            }
        }
    }

    private func clearToken(
        forServerID serverID: String,
        pushService: any PushRegistrationService
    ) async -> (cleared: Bool, errorMessage: String?) {
        do {
            _ = try await pushService.clearPushToken()
            stateStore.removeRecord(for: serverID)
            return (true, nil)
        } catch {
            let observeError = Self.normalizeError(error)
            if case .unauthorized = observeError {
                stateStore.removeRecord(for: serverID)
            }
            handlePushServiceError(observeError, serverID: serverID)
            let message: String?
            if case .cancelled = observeError {
                message = nil
            } else {
                message = observeError.localizedDescription
            }
            return (false, message)
        }
    }

    private func handlePushServiceError(_ error: any Error, serverID: String) {
        let observeError = Self.normalizeError(error)
        switch observeError {
        case .unauthorized,
            .fingerprintMismatch:
            onReenrollmentRequired?(serverID, observeError)
        case .cancelled:
            return
        default:
            lastErrorMessage = observeError.localizedDescription
        }
    }

    private static func normalizeError(_ error: any Error) -> ObserveError {
        if Task.isCancelled || error is CancellationError {
            return .cancelled
        }
        if let typed = error as? ObserveError {
            return typed
        }
        return .transport(message: error.localizedDescription)
    }
}
