// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

#if os(macOS)
    import AppKit
#endif

/// Platform-aware Glance presentation modifier using `.fullScreenCover` on iOS and native
/// macOS full-screen chromeless presentation (hidden sidebar & toolbar, balanced full-screen
/// toggle, and `didExitFullScreenNotification` sync) on macOS (§4.6).
@MainActor
internal struct ObserveGlancePresentationModifier: ViewModifier {
    let glanceController: DashboardGlanceController
    let serverURL: URL
    let rendererRegistry: DashboardWidgetRendererRegistry
    let navigation: DashboardNavigationActions
    let onReenroll: (ObserveError) -> Void

    #if os(macOS)
        @State private var hostedWindow: NSWindow?
        @State private var enteredFullScreenForGlance = false
        @State private var didExitFullScreenObserver: NSObjectProtocol?
    #endif

    func body(content: Content) -> some View {
        #if os(iOS)
            content.fullScreenCover(
                isPresented: Binding(
                    get: { glanceController.isPresented },
                    set: { presented in
                        if !presented {
                            glanceController.exit(reason: .userClose)
                        }
                    }
                )
            ) {
                glanceView
            }
        #else
            ZStack {
                content
                    .opacity(glanceController.isPresented ? 0 : 1)
                    .allowsHitTesting(!glanceController.isPresented)
                    .accessibilityHidden(glanceController.isPresented)
                if glanceController.isPresented {
                    glanceView
                        .zIndex(100)
                }
            }
            .toolbar(glanceController.isPresented ? .hidden : .automatic, for: .windowToolbar)
            .background(
                ObserveWindowAccessorView { window in
                    attachFullScreenObserver(to: window)
                }
                .frame(width: 0, height: 0)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            )
            .onChange(of: glanceController.isPresented) { _, presented in
                reconcileMacFullScreen(isPresented: presented)
            }
            .onDisappear {
                detachFullScreenObserver()
            }
        #endif
    }

    private var glanceView: some View {
        DashboardGlanceView(
            controller: glanceController,
            serverURL: serverURL,
            rendererRegistry: rendererRegistry,
            navigation: navigation,
            onReenroll: onReenroll
        )
    }

    #if os(macOS)
        private func attachFullScreenObserver(to window: NSWindow) {
            guard hostedWindow !== window else {
                return
            }
            detachFullScreenObserver()
            hostedWindow = window
            didExitFullScreenObserver = NotificationCenter.default.addObserver(
                forName: NSWindow.didExitFullScreenNotification,
                object: window,
                queue: .main
            ) { [weak glanceController] _ in
                Task { @MainActor in
                    guard let glanceController, glanceController.isPresented else {
                        return
                    }
                    glanceController.exit(reason: .userClose)
                }
            }
        }

        private func detachFullScreenObserver() {
            if let token = didExitFullScreenObserver {
                NotificationCenter.default.removeObserver(token)
                didExitFullScreenObserver = nil
            }
            hostedWindow = nil
        }

        private func reconcileMacFullScreen(isPresented: Bool) {
            guard let window = hostedWindow else {
                return
            }
            let isWindowFullScreen = window.styleMask.contains(.fullScreen)
            let canToggleFullScreen =
                window.collectionBehavior.contains(.fullScreenPrimary)
                || window.styleMask.contains(.resizable)
            if isPresented {
                if !isWindowFullScreen && canToggleFullScreen {
                    enteredFullScreenForGlance = true
                    window.toggleFullScreen(nil)
                } else {
                    enteredFullScreenForGlance = false
                }
            } else if enteredFullScreenForGlance {
                enteredFullScreenForGlance = false
                if isWindowFullScreen {
                    window.toggleFullScreen(nil)
                }
            }
        }
    #endif
}
