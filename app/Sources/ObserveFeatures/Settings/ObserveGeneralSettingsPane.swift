// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// General preferences pane for macOS Settings (`⌘,`, §4.4).
@MainActor
public struct ObserveGeneralSettingsPane: View {
    private let preferencesStore: ObserveShellPreferencesStore
    private let softwareUpdater: any ObserveSoftwareUpdating
    private let versionString: String

    @State private var defaultTimeRange: TimeRange
    @State private var defaultOpenTab: ObserveTab
    @State private var keepDisplayAwakeDuringGlance: Bool

    public init(
        preferencesStore: ObserveShellPreferencesStore = ObserveShellPreferencesStore(),
        softwareUpdater: any ObserveSoftwareUpdating = ObserveInertSoftwareUpdater(),
        versionString: String? = nil
    ) {
        self.preferencesStore = preferencesStore
        self.softwareUpdater = softwareUpdater
        self.versionString = versionString ?? Self.resolveAppVersionString()
        self._defaultTimeRange = State(initialValue: preferencesStore.loadLastTimeRange())
        self._defaultOpenTab = State(initialValue: preferencesStore.loadLastSelectedTab())
        self._keepDisplayAwakeDuringGlance = State(
            initialValue: preferencesStore.loadKeepDisplayAwakeDuringGlance()
        )
    }

    public var body: some View {
        Form {
            Section("New Windows") {
                Picker("Default time range", selection: $defaultTimeRange) {
                    ForEach(TimeRange.standardPresets, id: \.self) { preset in
                        Text(ObserveRangeSubtitleFormatter.subtitle(for: preset))
                            .tag(preset)
                    }
                }
                .onChange(of: defaultTimeRange) { _, newRange in
                    preferencesStore.saveLastTimeRange(newRange)
                }

                Picker("Open to", selection: $defaultOpenTab) {
                    ForEach(ObserveTab.allCases) { tab in
                        Text(tab.title).tag(tab)
                    }
                }
                .onChange(of: defaultOpenTab) { _, newTab in
                    preferencesStore.saveLastSelectedTab(newTab)
                }
            }

            Section("Glance") {
                Toggle("Keep display awake during Glance", isOn: $keepDisplayAwakeDuringGlance)
                    .onChange(of: keepDisplayAwakeDuringGlance) { _, newValue in
                        preferencesStore.saveKeepDisplayAwakeDuringGlance(newValue)
                    }
            }

            updatesSection

            Section {
                EmptyView()
            } footer: {
                Text(versionString)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .observeGroupedFormStyle()
        .scenePadding()
        .frame(width: 600)
    }

    @ViewBuilder
    private var updatesSection: some View {
        let controls = ObserveSoftwareUpdateControls(updater: softwareUpdater)
        Section("Updates") {
            Toggle(
                "Automatically check for updates",
                isOn: Binding(
                    get: { controls.automaticallyChecksForUpdates },
                    set: { controls.automaticallyChecksForUpdates = $0 }
                )
            )
            .disabled(!controls.isAutomaticCheckToggleEnabled)

            Toggle(
                "Automatically download and install updates",
                isOn: Binding(
                    get: { controls.automaticallyDownloadsUpdates },
                    set: { controls.automaticallyDownloadsUpdates = $0 }
                )
            )
            .disabled(!controls.isAutomaticDownloadToggleEnabled)
        }
    }

    private static func resolveAppVersionString() -> String {
        let bundle = Bundle.main
        guard bundle.bundleIdentifier?.hasPrefix("games.cafecito.") == true else {
            return formatVersionString(shortVersion: "0.1.0", buildNumber: "1")
        }
        let info = bundle.infoDictionary
        let shortVersion = info?["CFBundleShortVersionString"] as? String ?? "0.1.0"
        let buildNumber = info?["CFBundleVersion"] as? String ?? "1"
        return formatVersionString(shortVersion: shortVersion, buildNumber: buildNumber)
    }

    /// macOS builds use the marketing version as the build number, so the build is shown only when
    /// it adds information.
    static func formatVersionString(shortVersion: String, buildNumber: String) -> String {
        guard buildNumber != shortVersion else { return "Observe \(shortVersion)" }
        return "Observe \(shortVersion) (\(buildNumber))"
    }
}
