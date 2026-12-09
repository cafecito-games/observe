// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Header capsule server switcher matching `Main.html`, listing all enrolled ``ServerProfile``s
/// with active selection indicator and an **Add Server…** action.
@MainActor
public struct ObserveServerSwitcherView: View {
    private let shellStore: ObserveAppShellStore

    public init(shellStore: ObserveAppShellStore) {
        self.shellStore = shellStore
    }

    public var body: some View {
        Menu {
            Section("Servers") {
                ForEach(shellStore.enrolledProfiles) { profile in
                    Button {
                        Task {
                            await shellStore.switchServer(to: profile.id)
                        }
                    } label: {
                        if profile.id == shellStore.activeServer?.id {
                            Label(
                                "\(profile.displayName) · \(profile.hostDisplay)",
                                systemImage: "checkmark"
                            )
                        } else {
                            Text("\(profile.displayName) · \(profile.hostDisplay)")
                        }
                    }
                }
            }

            Divider()

            Button {
                shellStore.presentNotificationSettings()
            } label: {
                if shellStore.pushCoordinator.isPermissionDenied {
                    Label("Notifications · Off", systemImage: "bell.slash")
                } else {
                    Label("Notifications…", systemImage: "bell")
                }
            }

            Button {
                shellStore.presentGitHubSettings()
            } label: {
                Label("GitHub…", systemImage: "link")
            }

            Button {
                shellStore.presentAddServerSheet()
            } label: {
                Label("Add Server…", systemImage: "plus.circle")
            }
        } label: {
            HStack(spacing: ObserveSpacing.xs + ObserveSpacing.xxs) {
                Circle()
                    .fill(ObserveColors.severityHealthy)
                    .frame(width: 6, height: 6)
                    .accessibilityHidden(true)

                Text(activeServerLabel)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)

                if shellStore.pushCoordinator.isPermissionDenied {
                    Image(systemName: "bell.slash.fill")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.severityWarning)
                        .accessibilityHidden(true)
                }

                Image(systemName: "chevron.down")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.xs + ObserveSpacing.xxs)
            .background(ObserveColors.surfaceElevated)
            .overlay(
                Capsule()
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(Capsule())
        }
        .accessibilityLabel(switcherAccessibilityLabel)
    }

    private var switcherAccessibilityLabel: String {
        if shellStore.pushCoordinator.isPermissionDenied {
            return "Switch server, currently \(activeServerLabel), alert notifications off"
        }
        return "Switch server, currently \(activeServerLabel)"
    }

    private var activeServerLabel: String {
        guard let activeServer = shellStore.activeServer else {
            return "No server"
        }
        if activeServer.displayName == activeServer.hostDisplay {
            return activeServer.displayName
        }
        return "\(activeServer.displayName) · \(activeServer.hostDisplay)"
    }
}
