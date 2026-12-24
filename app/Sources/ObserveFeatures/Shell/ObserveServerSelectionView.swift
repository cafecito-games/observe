// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

@MainActor
internal struct ObserveServerSelectionView: View {
    @Environment(\.dismiss) private var dismiss

    @Bindable private var shellStore: ObserveAppShellStore
    private let onAddServer: () -> Void
    private let onPresentNotificationSettings: () -> Void
    private let onPresentGitHubSettings: () -> Void

    init(
        shellStore: ObserveAppShellStore,
        onAddServer: @escaping () -> Void,
        onPresentNotificationSettings: @escaping () -> Void,
        onPresentGitHubSettings: @escaping () -> Void
    ) {
        _shellStore = Bindable(shellStore)
        self.onAddServer = onAddServer
        self.onPresentNotificationSettings = onPresentNotificationSettings
        self.onPresentGitHubSettings = onPresentGitHubSettings
    }

    var body: some View {
        NavigationStack {
            List {
                Section("Select server") {
                    ForEach(shellStore.enrolledProfiles) { profile in
                        Button {
                            selectServer(profile)
                        } label: {
                            ServerSelectionRow(
                                profile: profile,
                                isActive: profile.id == shellStore.activeServer?.id
                            )
                        }
                        .buttonStyle(.plain)
                        .listRowBackground(
                            profile.id == shellStore.activeServer?.id
                                ? ObserveColors.surfaceSelected
                                : ObserveColors.surfaceElevated
                        )
                    }
                }

                Section {
                    Button(action: onAddServer) {
                        Label("Add server", systemImage: "plus")
                    }

                    Button(action: onPresentNotificationSettings) {
                        Label(notificationSettingsLabel, systemImage: notificationSettingsSystemImage)
                    }

                    Button(action: onPresentGitHubSettings) {
                        Label("GitHub integration", systemImage: "link")
                    }
                }
                .foregroundStyle(ObserveColors.textSecondary)
            }
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundSecondary)
            .navigationTitle("Servers")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close") {
                        dismiss()
                    }
                }

                ToolbarItem(placement: .primaryAction) {
                    NavigationLink("Manage") {
                        ObserveServerManagementView(shellStore: shellStore)
                    }
                }
            }
        }
        .tint(ObserveColors.accent)
    }

    private var notificationSettingsLabel: String {
        shellStore.pushCoordinator.isPermissionDenied ? "Notifications · Off" : "Notifications"
    }

    private var notificationSettingsSystemImage: String {
        shellStore.pushCoordinator.isPermissionDenied ? "bell.slash" : "bell"
    }

    private func selectServer(_ profile: ServerProfileSnapshot) {
        guard profile.id != shellStore.activeServer?.id else {
            dismiss()
            return
        }
        Task {
            await shellStore.switchServer(to: profile.id)
            dismiss()
        }
    }
}

@MainActor
private struct ServerSelectionRow: View {
    let profile: ServerProfileSnapshot
    let isActive: Bool

    var body: some View {
        HStack(spacing: ObserveSpacing.md) {
            Circle()
                .fill(ObserveColors.severityHealthy)
                .frame(width: 8, height: 8)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(profile.displayName)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text(profile.hostDisplay)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }

            Spacer(minLength: ObserveSpacing.sm)

            if isActive {
                Image(systemName: "checkmark")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accent)
                    .accessibilityHidden(true)
            }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityLabel(serverAccessibilityLabel)
    }

    private var serverAccessibilityLabel: String {
        let activeSuffix = isActive ? ", selected" : ""
        return "\(profile.displayName), \(profile.hostDisplay)\(activeSuffix)"
    }
}

@MainActor
private struct ObserveServerManagementView: View {
    @Bindable var shellStore: ObserveAppShellStore
    @State private var pendingRemoval: ServerProfileSnapshot?
    @State private var removalErrorMessage: String?

    var body: some View {
        List {
            Section {
                Text(
                    "Remove saved servers from this \(ObserveDeviceNoun.current). "
                        + "This does not contact or modify the server."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textTertiary)
                .listRowBackground(Color.clear)
                .listRowInsets(
                    EdgeInsets(
                        top: ObserveSpacing.sm,
                        leading: 0,
                        bottom: ObserveSpacing.sm,
                        trailing: 0
                    )
                )
            }

            Section {
                ForEach(shellStore.enrolledProfiles) { profile in
                    HStack(spacing: ObserveSpacing.md) {
                        serverMonogram(for: profile)

                        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                            HStack(spacing: ObserveSpacing.sm) {
                                Text(profile.displayName)
                                    .font(ObserveTypography.bodySemibold)
                                    .foregroundStyle(ObserveColors.textPrimary)
                                    .lineLimit(1)

                                if profile.id == shellStore.activeServer?.id {
                                    Text("ACTIVE")
                                        .font(ObserveTypography.microLabel)
                                        .tracking(ObserveTypography.sectionHeaderTracking)
                                        .foregroundStyle(ObserveColors.severityHealthy)
                                }
                            }

                            Text(profile.hostDisplay)
                                .font(ObserveTypography.caption)
                                .foregroundStyle(ObserveColors.textMuted)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }

                        Spacer(minLength: ObserveSpacing.sm)

                        Button {
                            pendingRemoval = profile
                        } label: {
                            Image(systemName: "trash")
                                .frame(width: 32, height: 32)
                        }
                        .buttonStyle(.plain)
                        .foregroundStyle(ObserveColors.severityCritical)
                        .accessibilityLabel("Remove \(profile.displayName)")
                    }
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                        Button(role: .destructive) {
                            pendingRemoval = profile
                        } label: {
                            Label("Remove", systemImage: "trash")
                        }
                    }
                    .contextMenu {
                        Button(role: .destructive) {
                            pendingRemoval = profile
                        } label: {
                            Label("Remove", systemImage: "trash")
                        }
                    }
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundSecondary)
        .navigationTitle("Manage Servers")
        .observeNavigationTitleDisplayMode(.inline)
        .alert(item: $pendingRemoval) { profile in
            Alert(
                title: Text("Remove “\(profile.displayName)”?"),
                message: Text(removalConfirmationMessage(for: profile)),
                primaryButton: .destructive(Text("Remove")) {
                    removeServer(profile)
                },
                secondaryButton: .cancel()
            )
        }
        .alert(
            "Couldn’t Remove Server",
            isPresented: Binding(
                get: { removalErrorMessage != nil },
                set: { isPresented in
                    if !isPresented {
                        removalErrorMessage = nil
                    }
                }
            ),
            actions: {
                Button("OK", role: .cancel) {
                    removalErrorMessage = nil
                }
            },
            message: {
                Text(removalErrorMessage ?? "The saved server could not be removed.")
            }
        )
    }

    private func serverMonogram(for profile: ServerProfileSnapshot) -> some View {
        Text(monogram(for: profile.displayName))
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.accentText)
            .frame(width: 34, height: 34)
            .background(ObserveColors.accentSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md)
                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md))
            .accessibilityHidden(true)
    }

    private func monogram(for displayName: String) -> String {
        let words = displayName.split(whereSeparator: \.isWhitespace)
        let initials = words.prefix(2).compactMap(\.first)
        if initials.count == 2 {
            return String(initials).uppercased()
        }
        return String(displayName.prefix(2)).uppercased()
    }

    private func removalConfirmationMessage(for profile: ServerProfileSnapshot) -> String {
        let base =
            "Its saved profile and credentials will be removed from this \(ObserveDeviceNoun.current). "
            + "The server itself is not changed."
        guard profile.id == shellStore.activeServer?.id, shellStore.enrolledProfiles.count > 1 else {
            return base
        }
        return "\(base) Observe will switch to another saved server."
    }

    private func removeServer(_ profile: ServerProfileSnapshot) {
        Task {
            do {
                try await shellStore.removeServer(id: profile.id)
            } catch {
                removalErrorMessage = error.localizedDescription
            }
        }
    }
}
