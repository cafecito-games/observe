// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import AuthenticationServices
import Foundation

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Injectable presentation-anchor provider supplying a `UIWindow` on iOS and an `NSWindow` on macOS
/// for `ASWebAuthenticationSession`.
@MainActor
public protocol ObservePresentationAnchorProviding: Sendable {
    func presentationAnchor() -> ASPresentationAnchor
}

/// Production ``ObservePresentationAnchorProviding`` selecting the active foreground key window on
/// iOS or the active key/main/first `NSWindow` on macOS.
@MainActor
public struct SystemObservePresentationAnchorProvider: ObservePresentationAnchorProviding {
    public init() {}

    public func presentationAnchor() -> ASPresentationAnchor {
        #if canImport(UIKit)
            let scenes = UIApplication.shared.connectedScenes
                .compactMap { $0 as? UIWindowScene }
            let foregroundScene = scenes.first { $0.activationState == .foregroundActive } ?? scenes.first
            if let keyWindow = foregroundScene?.windows.first(where: { $0.isKeyWindow }) {
                return keyWindow
            }
            if let firstWindow = foregroundScene?.windows.first {
                return firstWindow
            }
            return ASPresentationAnchor()
        #elseif canImport(AppKit)
            return Self.selectAppKitWindow(
                keyWindow: NSApp?.keyWindow,
                mainWindow: NSApp?.mainWindow,
                windows: NSApp?.windows ?? []
            ) ?? ASPresentationAnchor()
        #else
            return ASPresentationAnchor()
        #endif
    }

    #if canImport(AppKit) && !canImport(UIKit)
        internal static func selectAppKitWindow(
            keyWindow: NSWindow?,
            mainWindow: NSWindow?,
            windows: [NSWindow]
        ) -> NSWindow? {
            keyWindow ?? mainWindow ?? windows.first
        }
    #endif
}
