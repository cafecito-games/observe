// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Platform-aware Glance presentation modifier using `.fullScreenCover` on iOS and an in-window
/// chromeless overlay on macOS (native full-screen window toggling is wired in #511).
@MainActor
internal struct ObserveGlancePresentationModifier: ViewModifier {
    let glanceController: DashboardGlanceController
    let serverURL: URL
    let rendererRegistry: DashboardWidgetRendererRegistry
    let navigation: DashboardNavigationActions
    let onReenroll: (ObserveError) -> Void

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
            // macOS does not have `.fullScreenCover`; present Glance chromelessly in-window.
            ZStack {
                content
                if glanceController.isPresented {
                    glanceView
                        .zIndex(100)
                }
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
}
