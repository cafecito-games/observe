// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Production ``RemoteNotificationRegistering`` backed by `UIApplication.shared` on iOS and
/// `NSApplication.shared` / `NSWorkspace.shared` on macOS.
public struct SystemRemoteNotificationRegistrar: RemoteNotificationRegistering, Sendable {
    /// System Settings deep link opening the macOS Notifications settings pane.
    internal static let macOSNotificationSettingsURLString =
        ObserveSystemSettingsOpener.macOSNotificationSettingsURLString

    public init() {}

    @MainActor
    public func registerForRemoteNotifications() {
        #if canImport(UIKit)
            UIApplication.shared.registerForRemoteNotifications()
        #elseif canImport(AppKit)
            NSApplication.shared.registerForRemoteNotifications()
        #endif
    }

    @MainActor
    public func unregisterForRemoteNotifications() {
        #if canImport(UIKit)
            UIApplication.shared.unregisterForRemoteNotifications()
        #elseif canImport(AppKit)
            NSApplication.shared.unregisterForRemoteNotifications()
        #endif
    }

    @MainActor
    public func openNotificationSettings() async -> Bool {
        await ObserveSystemSettingsOpener.shared.openNotificationSettings()
    }

    @MainActor
    internal static func openFirstSupportedURL(
        candidates: [String],
        canOpenURL: (URL) -> Bool,
        openURL: (URL) async -> Bool
    ) async -> Bool {
        for rawURL in candidates {
            guard let url = URL(string: rawURL), canOpenURL(url) else {
                continue
            }
            return await openURL(url)
        }
        return false
    }

    @MainActor
    internal static func openNotificationSettingsURL(
        urlString: String,
        openURL: (URL) -> Bool
    ) -> Bool {
        guard let url = URL(string: urlString) else {
            return false
        }
        return openURL(url)
    }
}
