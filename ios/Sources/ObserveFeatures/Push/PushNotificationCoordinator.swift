// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import UserNotifications

/// Snapshot of the currently active enrolled server and its service container for push syncing.
@MainActor
public struct ActivePushServerTarget {
    public let profile: ServerProfileSnapshot
    public let services: ObserveServiceContainer

    public init(profile: ServerProfileSnapshot, services: ObserveServiceContainer) {
        self.profile = profile
        self.services = services
    }
}

/// Short-lived push service handle used to clear tokens on non-active enrolled servers when
/// notification permission is withdrawn.
public struct TransientPushServiceHandle: Sendable {
    public let service: any PushRegistrationService
    public let teardown: @Sendable () async -> Void

    public init(
        service: any PushRegistrationService,
        teardown: @escaping @Sendable () async -> Void = {}
    ) {
        self.service = service
        self.teardown = teardown
    }
}

/// `@MainActor @Observable` coordinator managing post-enrolment notification permission prompts,
/// APNs device token registration & rotation, server-side token clearing upon permission withdrawal,
/// and notification settings UI state.
@MainActor
@Observable
public final class PushNotificationCoordinator {
    /// Standard notification authorization options requested after enrolment succeeds.
    public static let requestedAuthorizationOptions: UNAuthorizationOptions = [.alert, .sound, .badge]

    public internal(set) var authorizationStatus: PushAuthorizationStatus = .notDetermined
    public internal(set) var hasCheckedAuthorization: Bool = false
    public internal(set) var isRegisteredOnActiveServer: Bool = false
    public internal(set) var activeRegistrationEnvironment: PushEnvironment?
    public internal(set) var activeServerSupportsPush: Bool = true
    public internal(set) var lastErrorMessage: String?
    public internal(set) var isRequestingPermission: Bool = false
    public internal(set) var isSyncingRegistration: Bool = false
    public internal(set) var lastClearedForWithdrawal: Bool = false
    public var isPresentingPermissionPrompt: Bool = false
    public var isPresentingNotificationSettings: Bool = false

    @ObservationIgnored
    internal let notificationCenter: any PushNotificationCenterProviding
    @ObservationIgnored
    internal let remoteRegistrar: any RemoteNotificationRegistering
    @ObservationIgnored
    internal let stateStore: PushRegistrationStateStore
    @ObservationIgnored
    internal let environment: PushEnvironment
    @ObservationIgnored
    internal let clock: ObserveClock

    @ObservationIgnored
    internal var latestDeviceTokenHex: String?
    @ObservationIgnored
    internal var activeServerProvider: (@MainActor () -> ActivePushServerTarget?)?
    @ObservationIgnored
    internal var enrolledServersProvider: (@MainActor () -> [ServerProfileSnapshot])?
    @ObservationIgnored
    internal var transientPushServiceProvider: (@MainActor (ServerProfileSnapshot) -> TransientPushServiceHandle?)?
    @ObservationIgnored
    internal var onReenrollmentRequired: (@MainActor (String, ObserveError) -> Void)?

    // Serializes all push registration/clearing mutations so overlapping permission or token
    // transitions cannot interleave across await points and leave server state out of sync.
    @ObservationIgnored
    internal var activeSyncTask: Task<Void, Never>?
    @ObservationIgnored
    internal var needsFollowUpSync: Bool = false
    @ObservationIgnored
    internal var pendingPostEnrollmentPromptCheck: Bool = false
    @ObservationIgnored
    internal var pendingRemoteRegistrationRequest: Bool = false
    @ObservationIgnored
    internal var needsForcedReregistration: Bool = false

    public init(
        notificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
        remoteRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
        userDefaults: UserDefaults = .standard,
        environment: PushEnvironment = .currentBuildDefault,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.notificationCenter = notificationCenter
        self.remoteRegistrar = remoteRegistrar
        self.stateStore = PushRegistrationStateStore(userDefaults: userDefaults)
        self.environment = environment
        self.clock = now
    }

    /// `true` when the user has denied notification permission in iOS Settings or at the system prompt.
    public var isPermissionDenied: Bool {
        authorizationStatus == .denied
    }

    /// `true` when notification permission has not yet been requested from iOS.
    public var canRequestPermission: Bool {
        authorizationStatus == .notDetermined
    }

    /// APNs environment (`sandbox` or `production`) used when registering device tokens.
    public var apnsEnvironment: PushEnvironment {
        environment
    }

    /// Connects the coordinator to the owning shell's active server and multi-server providers.
    public func bind(
        activeServerProvider: @escaping @MainActor () -> ActivePushServerTarget?,
        enrolledServersProvider: @escaping @MainActor () -> [ServerProfileSnapshot],
        transientPushServiceProvider: @escaping @MainActor (ServerProfileSnapshot) -> TransientPushServiceHandle?,
        onReenrollmentRequired: @escaping @MainActor (String, ObserveError) -> Void
    ) {
        self.activeServerProvider = activeServerProvider
        self.enrolledServersProvider = enrolledServersProvider
        self.transientPushServiceProvider = transientPushServiceProvider
        self.onReenrollmentRequired = onReenrollmentRequired
        refreshLocalRegistrationSnapshot()
    }

    /// Opens the Notifications settings sheet from the shell chrome.
    public func presentNotificationSettings() {
        isPresentingPermissionPrompt = false
        isPresentingNotificationSettings = true
    }

    /// Dismisses the Notifications settings sheet.
    public func dismissNotificationSettings() {
        isPresentingNotificationSettings = false
    }

    /// Evaluates push permission and registration right after an enrolment flow completes.
    ///
    /// Never prompts before enrolment. Presents the contextual explanation prompt once when
    /// notification authorization is `.notDetermined`, or registers immediately if already authorized.
    public func handleEnrollmentCompleted(
        profile: ServerProfileSnapshot,
        services: ObserveServiceContainer
    ) async {
        _ = services
        updateLocalState(for: profile)
        pendingPostEnrollmentPromptCheck = true
        pendingRemoteRegistrationRequest = true
        await enqueueSerializedSync()
    }

    /// Re-checks `UNAuthorizationStatus` when the app launches or returns to the foreground,
    /// registering for remote notifications when authorized or clearing server-side push tokens
    /// if the user withdrew permission in iOS Settings.
    public func refreshAuthorizationAndSync() async {
        pendingRemoteRegistrationRequest = true
        await enqueueSerializedSync()
    }

    /// Requests system notification permission after the user accepts Observe's contextual prompt.
    public func requestNotificationPermission() async {
        guard !isRequestingPermission else {
            return
        }
        isRequestingPermission = true
        lastErrorMessage = nil
        defer { isRequestingPermission = false }

        do {
            _ = try await notificationCenter.requestAuthorization(options: Self.requestedAuthorizationOptions)
        } catch {
            lastErrorMessage = error.localizedDescription
        }

        stateStore.hasCompletedPermissionPrompt = true
        isPresentingPermissionPrompt = false
        pendingRemoteRegistrationRequest = true
        await enqueueSerializedSync()
    }

    /// Dismisses the post-enrolment permission prompt without requesting system authorization.
    public func dismissPermissionPrompt() {
        stateStore.hasCompletedPermissionPrompt = true
        isPresentingPermissionPrompt = false
    }

    /// Records a remote-notification registration error reported by `UIApplicationDelegate`.
    public func handleRemoteRegistrationFailure(_ errorDescription: String) {
        let trimmed = errorDescription.trimmingCharacters(in: .whitespacesAndNewlines)
        lastErrorMessage = trimmed.isEmpty ? "Remote notification registration failed." : trimmed
    }

    /// Cleans up stored registration metadata when a server profile is revoked or deleted.
    public func handleServerRemoved(serverID: String) {
        stateStore.removeRecord(for: serverID)
        refreshLocalRegistrationSnapshot()
    }

    /// Retries APNs registration manually from the Notifications settings sheet.
    public func retryRegistration() async {
        lastErrorMessage = nil
        pendingRemoteRegistrationRequest = true
        await enqueueSerializedSync()
    }

    /// Opens iOS Settings so the user can re-enable or adjust notifications for Observe.
    @discardableResult
    public func openSystemNotificationSettings() async -> Bool {
        await remoteRegistrar.openNotificationSettings()
    }
}
