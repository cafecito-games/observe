// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Compact alias-first server context control that presents server selection and management.
@MainActor
public struct ObserveServerSwitcherView: View {
    private enum DeferredPresentation {
        case addServer
        case notificationSettings
        case gitHubSettings
    }

    @Bindable private var shellStore: ObserveAppShellStore
    @State private var isPresentingServers = false
    @State private var deferredPresentation: DeferredPresentation?

    public init(shellStore: ObserveAppShellStore) {
        _shellStore = Bindable(shellStore)
    }

    public var body: some View {
        Button {
            isPresentingServers = true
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
                    .frame(maxWidth: 112)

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
        .accessibilityHint("Opens server selection and management")
        .sheet(
            isPresented: $isPresentingServers,
            onDismiss: presentDeferredDestination,
            content: {
                ObserveServerSelectionView(
                    shellStore: shellStore,
                    onAddServer: {
                        deferPresentation(.addServer)
                    },
                    onPresentNotificationSettings: {
                        deferPresentation(.notificationSettings)
                    },
                    onPresentGitHubSettings: {
                        deferPresentation(.gitHubSettings)
                    }
                )
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
            }
        )
    }

    private var switcherAccessibilityLabel: String {
        if shellStore.pushCoordinator.isPermissionDenied {
            return "Switch server, currently \(activeServerLabel), alert notifications off"
        }
        return "Switch server, currently \(activeServerLabel)"
    }

    private var activeServerLabel: String {
        shellStore.activeServer?.displayName ?? "No server"
    }

    private func deferPresentation(_ presentation: DeferredPresentation) {
        deferredPresentation = presentation
        isPresentingServers = false
    }

    private func presentDeferredDestination() {
        guard let deferredPresentation else {
            return
        }
        self.deferredPresentation = nil
        switch deferredPresentation {
        case .addServer:
            shellStore.presentAddServerSheet()
        case .notificationSettings:
            shellStore.presentNotificationSettings()
        case .gitHubSettings:
            shellStore.presentGitHubSettings()
        }
    }
}
