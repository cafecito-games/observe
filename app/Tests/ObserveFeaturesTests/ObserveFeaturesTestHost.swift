// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import SwiftUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Cross-platform SwiftUI view hosting helpers for `ObserveFeaturesTests` on both iOS and macOS.
@MainActor
internal enum ObserveFeaturesTestHost {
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

    /// Convenience overload taking explicit `width` and `height`.
    @discardableResult
    internal static func layout<Content: View>(
        _ view: Content,
        width: CGFloat,
        height: CGFloat
    ) -> CGRect {
        layout(view, size: CGSize(width: width, height: height))
    }

    /// Hosts `view`, lays it out at `size`, and returns `sizeThatFits(in:)`.
    @discardableResult
    internal static func sizeThatFits<Content: View>(
        _ view: Content,
        in targetSize: CGSize
    ) -> CGSize {
        #if canImport(UIKit)
            let controller = UIHostingController(rootView: view)
            controller.view.frame = CGRect(origin: .zero, size: targetSize)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            return controller.sizeThatFits(in: targetSize)
        #elseif canImport(AppKit)
            ensureApplicationInitialized()
            let controller = NSHostingController(rootView: view)
            controller.view.frame = CGRect(origin: .zero, size: targetSize)
            controller.view.needsLayout = true
            controller.view.layoutSubtreeIfNeeded()
            return controller.sizeThatFits(in: targetSize)
        #endif
    }

    /// Retained window host supporting multi-step async UI state transitions in tests.
    @MainActor
    internal final class HostedWindow {
        #if canImport(UIKit)
            private let window: UIWindow
            private let controller: UIViewController

            internal var bounds: CGRect {
                controller.view.bounds
            }

            internal init<Content: View>(rootView: Content, size: CGSize) {
                let controller = UIHostingController(rootView: rootView)
                let frame = CGRect(origin: .zero, size: size)
                let window = UIWindow(frame: frame)
                window.rootViewController = controller
                window.makeKeyAndVisible()
                controller.view.frame = frame
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                self.window = window
                self.controller = controller
            }

            internal func teardown() {
                window.isHidden = true
                window.rootViewController = nil
            }
        #elseif canImport(AppKit)
            private let window: NSWindow
            private let hostingView: NSView

            internal var bounds: CGRect {
                hostingView.bounds
            }

            internal init<Content: View>(rootView: Content, size: CGSize) {
                ObserveFeaturesTestHost.ensureApplicationInitialized()
                let rect = CGRect(origin: .zero, size: size)
                let hostingView = NSHostingView(rootView: rootView)
                hostingView.sizingOptions = []
                hostingView.frame = rect
                let window = NSWindow(
                    contentRect: rect,
                    styleMask: [.borderless],
                    backing: .buffered,
                    defer: false
                )
                window.contentView = hostingView
                window.setFrame(rect, display: false)
                hostingView.frame = rect
                window.layoutIfNeeded()
                hostingView.layoutSubtreeIfNeeded()
                self.window = window
                self.hostingView = hostingView
            }

            internal func teardown() {
                window.orderOut(nil)
                window.contentView = nil
            }
        #endif
    }
}

#if canImport(UIKit)
    internal typealias ObserveHostingController<Content: View> = UIHostingController<Content>

    extension UIHostingController {
        internal func applyColorScheme(_ scheme: ColorScheme) {
            overrideUserInterfaceStyle = scheme == .dark ? .dark : .light
        }
    }
#elseif canImport(AppKit)
    /// Thin AppKit view proxy exposing the `frame`/`bounds`/`setNeedsLayout()`/`layoutIfNeeded()`
    /// surface used across SwiftUI hosting smoke tests.
    @MainActor
    internal final class ObserveHostedNSViewProxy {
        private let nsView: NSView

        internal init(nsView: NSView) {
            self.nsView = nsView
        }

        internal var frame: CGRect {
            get { nsView.frame }
            set { nsView.frame = newValue }
        }

        internal var bounds: CGRect {
            nsView.bounds
        }

        internal func setNeedsLayout() {
            nsView.needsLayout = true
        }

        internal func layoutIfNeeded() {
            nsView.layoutSubtreeIfNeeded()
        }
    }

    /// Cross-platform `NSHostingController` wrapper matching `UIHostingController`'s smoke-test
    /// layout API so widget, editor, and inspector hosting tests run natively on macOS.
    @MainActor
    internal final class ObserveHostingController<Content: View> {
        private let rootView: Content
        internal let controller: NSHostingController<Content>
        internal let view: ObserveHostedNSViewProxy

        internal init(rootView: Content) {
            _ = NSApplication.shared
            self.rootView = rootView
            self.controller = NSHostingController(rootView: rootView)
            self.controller.sizingOptions = []
            self.view = ObserveHostedNSViewProxy(nsView: controller.view)
        }

        internal func applyColorScheme(_ scheme: ColorScheme) {
            controller.view.appearance = NSAppearance(named: scheme == .dark ? .darkAqua : .aqua)
        }

        internal func sizeThatFits(in size: CGSize) -> CGSize {
            if size.height >= 1_000_000 {
                let idealView =
                    rootView
                    .frame(width: size.width)
                    .fixedSize(horizontal: false, vertical: true)
                let idealController = NSHostingController(rootView: idealView)
                idealController.view.appearance = controller.view.appearance
                return idealController.view.fittingSize
            }
            return controller.sizeThatFits(in: size)
        }
    }
#endif

extension View {
    /// Applies `.environment(\.horizontalSizeClass, sizeClass)` on iOS; reviewed no-op on macOS
    /// where `EnvironmentValues.horizontalSizeClass` is unavailable and layout is always `.regular`.
    @ViewBuilder
    internal func observeTestHorizontalSizeClass(_ sizeClass: UserInterfaceSizeClass) -> some View {
        #if os(iOS)
            self.environment(\.horizontalSizeClass, sizeClass)
        #else
            // Reviewed omission on macOS: macOS always resolves regular layout via observeHorizontalSizeClass.
            self
        #endif
    }
}
