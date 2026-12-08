// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import UserNotifications

/// `@MainActor` bridge connecting `UIApplicationDelegate` and `UNUserNotificationCenterDelegate`
/// callbacks to ``ObserveAppShellStore`` and ``PushNotificationCoordinator``.
///
/// Buffers cold-launch notifications and early APNs device tokens delivered before the SwiftUI
/// root hierarchy initializes so ``ObserveAppShellStore`` can resolve the target server and route
/// directly to Alert Detail synchronously with zero flash of the Now tab.
@MainActor
public final class ObservePushBridge {
    /// Process-wide bridge used by the production `ObserveApp` entry point.
    ///
    /// Tests should construct isolated `ObservePushBridge()` instances so parallel suites never
    /// share buffered launch state.
    public static let shared = ObservePushBridge()

    private var bufferedLaunchNotification: AlertPushNotification?
    private var bufferedDeviceTokenData: Data?
    private var bufferedRegistrationError: String?

    private var onOpenNotification: (@MainActor (AlertPushNotification) -> Void)?
    private var onReceiveDeviceToken: (@MainActor (Data) -> Void)?
    private var onFailToRegister: (@MainActor (String) -> Void)?

    public init() {}

    /// Pending notification buffered before the shell attached (primarily for cold launch).
    public var pendingLaunchNotification: AlertPushNotification? {
        bufferedLaunchNotification
    }

    /// Foreground presentation options for incoming notifications while Observe is active.
    public nonisolated static var defaultForegroundPresentationOptions: UNNotificationPresentationOptions {
        ObservePushPresentationPolicy.foregroundOptions
    }

    /// Foreground presentation options for incoming notifications while Observe is active.
    public func foregroundPresentationOptions(
        for userInfo: [AnyHashable: Any]
    ) -> UNNotificationPresentationOptions {
        ObservePushPresentationPolicy.foregroundOptions(for: userInfo)
    }

    /// Parses a `UNNotificationResponse` off-actor and hops to `@MainActor` with the `Sendable`
    /// ``AlertPushNotification`` so `UNUserNotificationCenterDelegate` stays Swift 6 strict-concurrency clean.
    public nonisolated func handleNotificationResponse(_ response: UNNotificationResponse) async {
        guard let parsed = AlertPushPayloadParser.parse(userInfo: response.notification.request.content.userInfo) else {
            return
        }
        await MainActor.run {
            self.didReceiveAlertNotification(parsed)
        }
    }

    /// Handles a remote notification dictionary received via `launchOptions[.remoteNotification]`.
    @discardableResult
    public func didReceiveLaunchNotification(
        _ userInfo: [AnyHashable: Any]
    ) -> AlertPushNotification? {
        didReceiveNotificationResponse(userInfo: userInfo)
    }

    /// Handles a notification tap delivered via `UNUserNotificationCenterDelegate`.
    @discardableResult
    public func didReceiveNotificationResponse(
        userInfo: [AnyHashable: Any]
    ) -> AlertPushNotification? {
        guard let parsed = AlertPushPayloadParser.parse(userInfo: userInfo) else {
            return nil
        }
        didReceiveAlertNotification(parsed)
        return parsed
    }

    /// Delivers a parsed ``AlertPushNotification`` immediately when attached, or buffers it for
    /// synchronous cold-launch consumption by ``ObserveAppShellStore``.
    public func didReceiveAlertNotification(_ notification: AlertPushNotification) {
        if let onOpenNotification {
            onOpenNotification(notification)
        } else {
            bufferedLaunchNotification = notification
        }
    }

    /// Forwards an APNs device token delivered by `UIApplicationDelegate`.
    public func didRegisterDeviceToken(_ tokenData: Data) {
        bufferedDeviceTokenData = tokenData
        bufferedRegistrationError = nil
        onReceiveDeviceToken?(tokenData)
    }

    /// Forwards an APNs registration failure delivered by `UIApplicationDelegate`.
    public func didFailToRegisterForRemoteNotifications(_ errorDescription: String) {
        bufferedRegistrationError = errorDescription
        onFailToRegister?(errorDescription)
    }

    /// Atomically consumes and clears any buffered cold-launch notification during shell startup.
    public func consumeBufferedLaunchNotification() -> AlertPushNotification? {
        defer { bufferedLaunchNotification = nil }
        return bufferedLaunchNotification
    }

    /// Attaches live shell handlers and replays any early device token or registration failure
    /// buffered before the shell initialized.
    public func attach(
        onOpenNotification: @escaping @MainActor (AlertPushNotification) -> Void,
        onReceiveDeviceToken: @escaping @MainActor (Data) -> Void,
        onFailToRegister: @escaping @MainActor (String) -> Void
    ) {
        self.onOpenNotification = onOpenNotification
        self.onReceiveDeviceToken = onReceiveDeviceToken
        self.onFailToRegister = onFailToRegister

        if let tokenData = bufferedDeviceTokenData {
            onReceiveDeviceToken(tokenData)
        }
        if let errorDescription = bufferedRegistrationError {
            onFailToRegister(errorDescription)
        }
    }

    /// Detaches handlers (useful when tearing down a shell instance).
    public func detach() {
        onOpenNotification = nil
        onReceiveDeviceToken = nil
        onFailToRegister = nil
    }
}
