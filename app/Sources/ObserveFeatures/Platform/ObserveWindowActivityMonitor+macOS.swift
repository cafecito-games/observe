// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

#if os(macOS)
    import AppKit

    extension ObserveWindowActivityMonitor {
        /// Binds this monitor to `window`, syncing initial occlusion/miniaturized state immediately
        /// and observing subsequent window notifications.
        public func attach(to window: NSWindow) {
            guard observedWindow !== window else {
                return
            }
            detachWindowObservers()
            observedWindow = window

            let initial = ObserveWindowActivityState(
                isWindowVisible: window.occlusionState.contains(.visible),
                isMiniaturized: window.isMiniaturized,
                isAppHidden: NSApp?.isHidden ?? false,
                areScreensAsleep: state.areScreensAsleep,
                isSessionInactive: state.isSessionInactive,
                isSystemAsleep: state.isSystemAsleep
            )
            state = initial
            effectiveScenePhase = initial.targetPhase
            pendingTransitionTask?.cancel()
            pendingTransitionTask = nil
            installWindowObservers(for: window)
        }

        /// Removes all notification observers (automatically invoked on teardown).
        public func detach() {
            pendingTransitionTask?.cancel()
            pendingTransitionTask = nil
            detachWindowObservers()
        }

        internal func installGlobalObservers() {
            installAppHideObservers()
            installWorkspacePowerObservers()
        }

        private func detachWindowObservers() {
            windowTokenBag.removeAll()
            observedWindow = nil
        }

        private func installWindowObservers(for window: NSWindow) {
            let center = NotificationCenter.default
            observe(
                center: center,
                name: NSWindow.didChangeOcclusionStateNotification,
                object: window,
                in: windowTokenBag
            ) { [weak window] monitor in
                guard let window else { return }
                monitor.handleWindowOcclusionChanged(isVisible: window.occlusionState.contains(.visible))
            }
            observe(
                center: center,
                name: NSWindow.didMiniaturizeNotification,
                object: window,
                in: windowTokenBag
            ) { monitor in
                monitor.handleWindowMiniaturizedChanged(true)
            }
            observe(
                center: center,
                name: NSWindow.didDeminiaturizeNotification,
                object: window,
                in: windowTokenBag
            ) { monitor in
                monitor.handleWindowMiniaturizedChanged(false)
            }
        }

        private func installAppHideObservers() {
            let center = NotificationCenter.default
            observe(center: center, name: NSApplication.didHideNotification, in: globalTokenBag) {
                $0.handleApplicationHiddenChanged(true)
            }
            observe(center: center, name: NSApplication.didUnhideNotification, in: globalTokenBag) {
                $0.handleApplicationHiddenChanged(false)
            }
        }

        private func installWorkspacePowerObservers() {
            let center = NSWorkspace.shared.notificationCenter
            observe(center: center, name: NSWorkspace.screensDidSleepNotification, in: globalTokenBag) {
                $0.handleScreensAsleepChanged(true)
            }
            observe(center: center, name: NSWorkspace.screensDidWakeNotification, in: globalTokenBag) {
                $0.handleScreensAsleepChanged(false)
            }
            observe(center: center, name: NSWorkspace.sessionDidResignActiveNotification, in: globalTokenBag) {
                $0.handleSessionActiveChanged(false)
            }
            observe(center: center, name: NSWorkspace.sessionDidBecomeActiveNotification, in: globalTokenBag) {
                $0.handleSessionActiveChanged(true)
            }
            observe(center: center, name: NSWorkspace.willSleepNotification, in: globalTokenBag) {
                $0.handleSystemAsleepChanged(true)
            }
            observe(center: center, name: NSWorkspace.didWakeNotification, in: globalTokenBag) {
                $0.handleSystemAsleepChanged(false)
            }
        }

        private func observe(
            center: NotificationCenter,
            name: Notification.Name,
            object: Any? = nil,
            in bag: ObserveNotificationTokenBag,
            handler: @escaping @MainActor (ObserveWindowActivityMonitor) -> Void
        ) {
            let token = center.addObserver(forName: name, object: object, queue: .main) { [weak self] _ in
                Task { @MainActor in
                    guard let self else { return }
                    handler(self)
                }
            }
            bag.append(token, in: center)
        }
    }

    /// Zero-size `NSViewRepresentable` bridging a SwiftUI view hierarchy to its hosting `NSWindow`.
    @MainActor
    internal struct ObserveWindowAccessorView: NSViewRepresentable {
        let onResolveWindow: @MainActor (NSWindow) -> Void

        func makeNSView(context: Context) -> WindowObserverNSView {
            let view = WindowObserverNSView()
            view.onResolveWindow = onResolveWindow
            return view
        }

        func updateNSView(_ nsView: WindowObserverNSView, context: Context) {
            nsView.onResolveWindow = onResolveWindow
            if let window = nsView.window {
                onResolveWindow(window)
            }
        }

        @MainActor
        final class WindowObserverNSView: NSView {
            var onResolveWindow: (@MainActor (NSWindow) -> Void)?
            private weak var lastReportedWindow: NSWindow?

            override func viewDidMoveToWindow() {
                super.viewDidMoveToWindow()
                guard let window, window !== lastReportedWindow else {
                    return
                }
                lastReportedWindow = window
                onResolveWindow?(window)
            }
        }
    }

    private struct ObserveMacWindowActivityModifier: ViewModifier {
        @State private var monitor = ObserveWindowActivityMonitor()
        let onResolveWindow: (@MainActor (NSWindow) -> Void)?

        func body(content: Content) -> some View {
            content
                .environment(\.observeEffectiveScenePhase, monitor.effectiveScenePhase)
                .background(
                    ObserveWindowAccessorView { window in
                        monitor.attach(to: window)
                        onResolveWindow?(window)
                    }
                    .frame(width: 0, height: 0)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
                )
        }
    }

    extension View {
        /// Attaches a per-window ``ObserveWindowActivityMonitor`` publishing
        /// `@Environment(\.observeEffectiveScenePhase)` on macOS.
        @MainActor
        public func observeMacWindowActivityMonitor(
            onResolveWindow: (@MainActor (NSWindow) -> Void)? = nil
        ) -> some View {
            modifier(ObserveMacWindowActivityModifier(onResolveWindow: onResolveWindow))
        }
    }
#endif
