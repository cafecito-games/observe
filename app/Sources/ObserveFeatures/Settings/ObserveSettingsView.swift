// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

#if os(macOS)
    /// Native macOS Settings window (`⌘,`, §4.4) hosting General, Servers, Notifications, and GitHub
    /// panes in a fixed-width 600 pt tabbed preferences window.
    @MainActor
    public struct ObserveSettingsView: View {
        @Bindable private var coordinator: ObserveMacAppCoordinator

        public init(coordinator: ObserveMacAppCoordinator = .shared) {
            self.coordinator = coordinator
        }

        public var body: some View {
            TabView(selection: $coordinator.selectedSettingsTab) {
                ObserveGeneralSettingsPane(
                    preferencesStore: coordinator.preferencesStore,
                    softwareUpdater: coordinator.softwareUpdater
                )
                .tabItem {
                    Label("General", systemImage: "gearshape")
                }
                .tag(ObserveSettingsTab.general)

                ObserveServersSettingsPane(coordinator: coordinator)
                    .tabItem {
                        Label("Servers", systemImage: "server.rack")
                    }
                    .tag(ObserveSettingsTab.servers)

                ObserveNotificationsSettingsPane(coordinator: coordinator)
                    .tabItem {
                        Label("Notifications", systemImage: "bell.badge")
                    }
                    .tag(ObserveSettingsTab.notifications)

                ObserveGitHubSettingsPane(coordinator: coordinator)
                    .tabItem {
                        Label("GitHub", systemImage: "chevron.left.forwardslash.chevron.right")
                    }
                    .tag(ObserveSettingsTab.gitHub)
            }
            .frame(width: 600)
        }
    }
#endif
