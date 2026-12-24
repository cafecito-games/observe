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
        "x-apple.systempreferences:com.apple.Notifications-Settings.extension"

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
        #if canImport(UIKit)
            return await Self.openFirstSupportedURL(
                candidates: [
                    UIApplication.openNotificationSettingsURLString,
                    UIApplication.openSettingsURLString,
                ],
                canOpenURL: { UIApplication.shared.canOpenURL($0) },
                openURL: { await UIApplication.shared.open($0) }
            )
        #elseif canImport(AppKit)
            return Self.openNotificationSettingsURL(
                urlString: Self.macOSNotificationSettingsURLString,
                openURL: { NSWorkspace.shared.open($0) }
            )
        #else
            return false
        #endif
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
