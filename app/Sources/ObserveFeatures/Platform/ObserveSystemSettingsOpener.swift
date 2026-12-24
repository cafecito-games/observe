// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Injectable seam for opening OS notification settings on iOS and macOS.
@MainActor
public protocol ObserveSystemSettingsOpening: Sendable {
    /// Opens the platform's Notifications settings screen for Observe.
    @discardableResult
    func openNotificationSettings() async -> Bool
}

/// Production ``ObserveSystemSettingsOpening`` backed by `UIApplication.shared` on iOS and
/// `NSWorkspace.shared` on macOS.
@MainActor
public struct ObserveSystemSettingsOpener: ObserveSystemSettingsOpening {
    /// System Settings deep link opening the macOS Notifications settings pane.
    public nonisolated static let macOSNotificationSettingsURLString =
        "x-apple.systempreferences:com.apple.Notifications-Settings.extension"

    public static let shared = ObserveSystemSettingsOpener()

    public init() {}

    @discardableResult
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
