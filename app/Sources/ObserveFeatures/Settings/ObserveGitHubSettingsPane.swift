// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// GitHub Integration preferences pane for macOS Settings (`⌘,`, §4.4 P1).
@MainActor
public struct ObserveGitHubSettingsPane: View {
    private let coordinator: ObserveMacAppCoordinator
    private let injectedProfiles: [ServerProfileSnapshot]?
    private let injectedStore: GitHubIntegrationStore?

    @State private var profiles: [ServerProfileSnapshot] = []
    @State private var selectedServerID: String?
    @State private var store: GitHubIntegrationStore?

    public init(
        coordinator: ObserveMacAppCoordinator = .shared,
        previewProfiles: [ServerProfileSnapshot]? = nil,
        previewStore: GitHubIntegrationStore? = nil
    ) {
        self.coordinator = coordinator
        self.injectedProfiles = previewProfiles
        self.injectedStore = previewStore
        self._profiles = State(initialValue: previewProfiles ?? [])
        self._selectedServerID = State(initialValue: previewProfiles?.first?.id)
        self._store = State(initialValue: previewStore)
    }

    public var body: some View {
        Form {
            Section {
                if profiles.isEmpty {
                    LabeledContent("Server", value: "No enrolled servers")
                } else {
                    Picker("Server", selection: $selectedServerID) {
                        ForEach(profiles) { profile in
                            Text(profile.displayName).tag(Optional(profile.id))
                        }
                    }
                }
            }

            if let store {
                gitHubBody(store: store)
            } else {
                Section("Connection") {
                    Text("Connect to an Observe server to manage GitHub issue filing and project links.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .observeGroupedFormStyle()
        .scenePadding()
        .frame(width: 600)
        .frame(minHeight: 490)
        .onAppear {
            if injectedProfiles == nil {
                reloadProfiles()
            }
        }
        .onChange(of: coordinator.profilesRevision) { _, _ in
            if injectedProfiles == nil {
                reloadProfiles()
            }
        }
        .onChange(of: selectedServerID) { _, newID in
            if injectedStore == nil {
                rebuildStore(for: newID)
            }
        }
        .task(id: selectedServerID) {
            await store?.loadIfNeeded()
        }
    }

    @ViewBuilder
    private func gitHubBody(store: GitHubIntegrationStore) -> some View {
        switch store.statusState {
        case .idle,
            .loading:
            Section("Connection") {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Checking GitHub status…")
                        .foregroundStyle(.secondary)
                }
            }
        case .failed(let error):
            Section("Connection") {
                Text(error.localizedDescription)
                    .foregroundStyle(ObserveColors.severityCritical)
                Button("Retry") {
                    Task { await store.load() }
                }
            }
        case .loaded(let status):
            loadedGitHubSections(store: store, status: status)
        }
    }

    @ViewBuilder
    private func loadedGitHubSections(
        store: GitHubIntegrationStore,
        status: ObserveGitHubStatus
    ) -> some View {
        if let banner = store.bannerMessage {
            Section {
                Text(banner.text)
                    .foregroundStyle(
                        banner.kind == .error ? ObserveColors.severityCritical : ObserveColors.severityHealthy
                    )
            }
        }

        if !status.isAvailableForFiling {
            Section("GitHub App") {
                Text(Self.unconfiguredServerMessage)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
        } else {
            connectionDetailsSection(store: store, status: status)
            if status.connected {
                projectRepositoriesSection(store: store)
            }
        }
    }

    private func connectionDetailsSection(
        store: GitHubIntegrationStore,
        status: ObserveGitHubStatus
    ) -> some View {
        Section("Connection") {
            LabeledContent("Status") {
                Text(status.connected ? "Connected" : "Not connected")
                    .foregroundStyle(
                        status.connected ? ObserveColors.severityHealthy : ObserveColors.severityWarning
                    )
            }
            if let login = status.userLogin {
                LabeledContent("GitHub user", value: "@\(login)")
            }
            if let account = status.accountLogin {
                LabeledContent("Installation", value: account)
            }
            if let appName = status.appName ?? status.appSlug {
                LabeledContent("GitHub App", value: appName)
            }
            connectionActionButtons(store: store, status: status)
        }
    }

    private func connectionActionButtons(
        store: GitHubIntegrationStore,
        status: ObserveGitHubStatus
    ) -> some View {
        HStack(spacing: 8) {
            if !status.connected && status.canConnectViaOAuth {
                Button(store.isConnecting ? "Connecting…" : "Connect GitHub") {
                    Task { await store.connectGitHub(mode: .install) }
                }
                .buttonStyle(.borderedProminent)
                .disabled(store.isConnecting)
            } else if status.canDisconnect {
                Button(store.isConnecting ? "Connecting…" : "Manage Access") {
                    Task { await store.connectGitHub(mode: .install) }
                }
                .disabled(store.isConnecting || store.isDisconnecting)

                Button(store.isDisconnecting ? "Disconnecting…" : "Disconnect", role: .destructive) {
                    Task { await store.disconnectGitHub() }
                }
                .disabled(store.isConnecting || store.isDisconnecting)
            }
        }
    }

    private func projectRepositoriesSection(store: GitHubIntegrationStore) -> some View {
        Section("Project Repositories") {
            if store.projects.isEmpty {
                Text("No projects configured on this server.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(store.projects) { project in
                    LabeledContent(project.slug) {
                        Text(project.gitHubRepo ?? "Not linked")
                            .font(.system(size: 12, design: .monospaced))
                            .foregroundStyle(project.gitHubRepo == nil ? .secondary : .primary)
                    }
                }
            }
        }
    }

    private func reloadProfiles() {
        let fetched = (try? coordinator.makeProfileStore().fetchSnapshots()) ?? []
        profiles = fetched
        if let current = selectedServerID, fetched.contains(where: { $0.id == current }) {
            if store == nil {
                rebuildStore(for: current)
            }
            return
        }
        let targetID =
            coordinator.preferredTargetWindow()?.shellStore?.activeServer?.id
            ?? fetched.first(where: { $0.isActive })?.id
            ?? fetched.first?.id
        selectedServerID = targetID
        rebuildStore(for: targetID)
    }

    private func rebuildStore(for serverID: String?) {
        guard let serverID else {
            store = nil
            return
        }
        store = coordinator.makeGitHubStore(for: serverID)?.store
    }

    internal static var unconfiguredServerMessage: AttributedString {
        var command = AttributedString("observe github setup")
        command.font = .system(.callout, design: .monospaced)

        var message = AttributedString("Run ")
        message.append(command)
        message.append(AttributedString(" on your Observe server to enable GitHub issue filing."))
        return message
    }
}
