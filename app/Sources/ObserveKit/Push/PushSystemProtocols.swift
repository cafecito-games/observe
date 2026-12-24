// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import UIKit
import UserNotifications

/// Normalized notification permission status decoupled from `UNAuthorizationStatus` for
/// deterministic testing across authorization transitions.
public enum PushAuthorizationStatus: String, Sendable, Hashable, CaseIterable {
    case notDetermined
    case denied
    case authorized
    case provisional
    case ephemeral

    public init(unStatus: UNAuthorizationStatus) {
        switch unStatus {
        case .notDetermined:
            self = .notDetermined
        case .denied:
            self = .denied
        case .authorized:
            self = .authorized
        case .provisional:
            self = .provisional
        case .ephemeral:
            self = .ephemeral
        @unknown default:
            self = .denied
        }
    }

    /// `true` when iOS will deliver alert push notifications to the user.
    public var isAuthorizedForAlerts: Bool {
        switch self {
        case .authorized,
            .provisional,
            .ephemeral:
            return true
        case .notDetermined,
            .denied:
            return false
        }
    }
}

/// Foreground presentation policy for incoming Observe alert notifications.
public enum ObservePushPresentationPolicy: Sendable {
    /// Presentation options returned from `UNUserNotificationCenterDelegate.userNotificationCenter(_:willPresent:)`
    /// so firing alert notifications arriving while Observe is open are visibly presented rather than swallowed.
    public static let foregroundOptions: UNNotificationPresentationOptions = [.banner, .list, .sound]

    /// Resolves the foreground presentation options for an incoming notification payload.
    public static func foregroundOptions(for userInfo: [AnyHashable: Any]) -> UNNotificationPresentationOptions {
        _ = userInfo
        return foregroundOptions
    }
}

/// Injectable seam over `UNUserNotificationCenter` for checking and requesting notification authorization.
public protocol PushNotificationCenterProviding: Sendable {
    func authorizationStatus() async -> PushAuthorizationStatus
    func requestAuthorization(options: UNAuthorizationOptions) async throws -> Bool
}

/// Production ``PushNotificationCenterProviding`` backed by `UNUserNotificationCenter.current()`.
public struct SystemPushNotificationCenterProvider: PushNotificationCenterProviding, Sendable {
    public init() {}

    public func authorizationStatus() async -> PushAuthorizationStatus {
        guard Self.hasAppBundle else {
            return .notDetermined
        }
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        return PushAuthorizationStatus(unStatus: settings.authorizationStatus)
    }

    public func requestAuthorization(options: UNAuthorizationOptions) async throws -> Bool {
        guard Self.hasAppBundle else {
            return false
        }
        return try await UNUserNotificationCenter.current().requestAuthorization(options: options)
    }

    private static var hasAppBundle: Bool {
        Bundle.main.bundleURL.pathExtension == "app" && Bundle.main.bundleIdentifier != nil
    }
}

/// Injectable seam over `UIApplication` remote notification registration and system settings navigation.
public protocol RemoteNotificationRegistering: Sendable {
    @MainActor func registerForRemoteNotifications()
    @MainActor func unregisterForRemoteNotifications()
    @MainActor func openNotificationSettings() async -> Bool
}

/// Production ``RemoteNotificationRegistering`` backed by `UIApplication.shared`.
public struct SystemRemoteNotificationRegistrar: RemoteNotificationRegistering, Sendable {
    public init() {}

    @MainActor
    public func registerForRemoteNotifications() {
        UIApplication.shared.registerForRemoteNotifications()
    }

    @MainActor
    public func unregisterForRemoteNotifications() {
        UIApplication.shared.unregisterForRemoteNotifications()
    }

    @MainActor
    public func openNotificationSettings() async -> Bool {
        let candidates = [
            UIApplication.openNotificationSettingsURLString,
            UIApplication.openSettingsURLString,
        ]
        for rawURL in candidates {
            guard let url = URL(string: rawURL), UIApplication.shared.canOpenURL(url) else {
                continue
            }
            return await UIApplication.shared.open(url)
        }
        return false
    }
}
