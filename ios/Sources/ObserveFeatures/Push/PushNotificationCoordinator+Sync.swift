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
        await enqueueSerializedSync()
    }

    /// Synchronizes push token registration after switching the active enrolled server.
    public func handleActiveServerChanged(
        profile: ServerProfileSnapshot,
        services: ObserveServiceContainer
    ) async {
        _ = services
        updateLocalState(for: profile)
        if latestDeviceTokenHex == nil {
            pendingRemoteRegistrationRequest = true
        }
        await enqueueSerializedSync()
    }

    internal func enqueueSerializedSync() async {
        needsFollowUpSync = true
        if let existingTask = activeSyncTask {
            await existingTask.value
            while let chainedTask = activeSyncTask {
                await chainedTask.value
            }
            return
        }

        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            while self.needsFollowUpSync {
                self.needsFollowUpSync = false
                await self.performSyncPass()
            }
            self.activeSyncTask = nil
        }
        activeSyncTask = task
        await task.value
    }

    private func performSyncPass() async {
        let shouldCheckEnrollmentPrompt = pendingPostEnrollmentPromptCheck
        pendingPostEnrollmentPromptCheck = false
        let shouldRequestRemoteRegistration = pendingRemoteRegistrationRequest
        pendingRemoteRegistrationRequest = false

        let status = await notificationCenter.authorizationStatus()
        authorizationStatus = status
        hasCheckedAuthorization = true

        guard let activeTarget = activeServerProvider?() else {
            isRegisteredOnActiveServer = false
            activeRegistrationEnvironment = nil
            return
        }

        updateLocalState(for: activeTarget.profile)

        switch status {
        case .notDetermined:
            let canPrompt = Self.supportsAlertPush(activeTarget.profile) && !stateStore.hasCompletedPermissionPrompt
            if shouldCheckEnrollmentPrompt && canPrompt {
                isPresentingPermissionPrompt = true
            } else {
                refreshLocalRegistrationSnapshot()
            }
        case .authorized,
            .provisional,
            .ephemeral:
            lastClearedForWithdrawal = false
            guard Self.supportsAlertPush(activeTarget.profile) else {
                return
            }
            if shouldRequestRemoteRegistration {
                remoteRegistrar.registerForRemoteNotifications()
            }
            if let tokenHex = latestDeviceTokenHex {
                await registerTokenIfNeeded(
                    tokenHex,
                    on: activeTarget.profile,
                    pushService: activeTarget.services.push
                )
            }
        case .denied:
            await clearTokensForPermissionWithdrawal()
        }
    }

    internal func registerTokenIfNeeded(
        _ hexToken: String,
        on profile: ServerProfileSnapshot,
        pushService: any PushRegistrationService
    ) async {
        let digest = PushTokenDigest.sha256Hex(of: hexToken)
        let mustForceRegister = stateStore.needsForcedReregistration(for: profile.id)
        if !mustForceRegister, let existing = stateStore.record(for: profile.id) {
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
            stateStore.clearNeedsForcedReregistration(for: profile.id)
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
        // Mark before awaiting DELETE so an ambiguous transport error forces re-registration
        // for this server specifically if permission is restored later.
        stateStore.markNeedsForcedReregistration(for: serverID)
        do {
            _ = try await pushService.clearPushToken()
            stateStore.removeRecord(for: serverID)
            stateStore.clearNeedsForcedReregistration(for: serverID)
            return (true, nil)
        } catch {
            let observeError = Self.normalizeError(error)
            if case .unauthorized = observeError {
                stateStore.removeRecord(for: serverID)
                stateStore.clearNeedsForcedReregistration(for: serverID)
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
