// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import SwiftUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Cross-platform SwiftUI view hosting helpers for `ObserveUITests` on iOS and macOS.
@MainActor
internal enum ObserveUITestHost {
    #if canImport(AppKit) && !canImport(UIKit)
        private static func ensureApplicationInitialized() {
            _ = NSApplication.shared
        }
    #endif

    /// Hosts `view` at `size`, forces a full layout pass, and returns the laid-out bounds.
    @discardableResult
    internal static func layout<Content: View>(
        _ view: Content,
        size: CGSize
    ) -> CGRect {
        #if canImport(UIKit)
            let controller = UIHostingController(rootView: view)
            controller.view.frame = CGRect(origin: .zero, size: size)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            return controller.view.bounds
        #elseif canImport(AppKit)
            ensureApplicationInitialized()
            let controller = NSHostingController(rootView: view)
            controller.view.frame = CGRect(origin: .zero, size: size)
            controller.view.needsLayout = true
            controller.view.layoutSubtreeIfNeeded()
            return controller.view.bounds
        #endif
    }

    /// Hosts `view`, performs layout within `layoutSize` (if provided), and measures `sizeThatFits(in:)`.
    internal static func sizeThatFits<Content: View>(
        _ view: Content,
        in targetSize: CGSize,
        layoutSize: CGSize? = nil,
        colorScheme: ColorScheme? = nil
    ) -> CGSize {
        #if canImport(UIKit)
            let controller = UIHostingController(rootView: view)
            if let colorScheme {
                controller.overrideUserInterfaceStyle = colorScheme == .dark ? .dark : .light
            }
            if let layoutSize {
                controller.view.frame = CGRect(origin: .zero, size: layoutSize)
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
            }
            return controller.sizeThatFits(in: targetSize)
        #elseif canImport(AppKit)
            ensureApplicationInitialized()
            if targetSize.height >= 1_000_000 {
                let idealView =
                    view
                    .frame(width: targetSize.width)
                    .fixedSize(horizontal: false, vertical: true)
                let controller = NSHostingController(rootView: idealView)
                if let colorScheme {
                    controller.view.appearance = NSAppearance(named: colorScheme == .dark ? .darkAqua : .aqua)
                }
                return controller.view.fittingSize
            }
            let controller = NSHostingController(rootView: view)
            if let colorScheme {
                controller.view.appearance = NSAppearance(named: colorScheme == .dark ? .darkAqua : .aqua)
            }
            if let layoutSize {
                controller.view.frame = CGRect(origin: .zero, size: layoutSize)
                controller.view.needsLayout = true
                controller.view.layoutSubtreeIfNeeded()
            }
            return controller.sizeThatFits(in: targetSize)
        #endif
    }
}
