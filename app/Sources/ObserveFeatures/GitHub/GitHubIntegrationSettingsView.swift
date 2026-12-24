// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Settings sheet for connecting GitHub via OAuth (`ASWebAuthenticationSession`) and binding
/// Observe projects to target GitHub repositories and default labels.
@MainActor
public struct GitHubIntegrationSettingsView: View {
    @State internal var store: GitHubIntegrationStore
    internal let activeServerName: String?
    internal let serverURL: URL?
    internal let onDismiss: () -> Void

    public init(
        store: GitHubIntegrationStore,
        activeServerName: String? = nil,
        serverURL: URL? = nil,
        onDismiss: @escaping () -> Void
    ) {
        self._store = State(initialValue: store)
        self.activeServerName = activeServerName
        self.serverURL = serverURL
        self.onDismiss = onDismiss
    }

    public var body: some View {
        NavigationStack {
            contentBody
                .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
                .navigationTitle("GitHub Integration")
                .observeNavigationTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") {
                            onDismiss()
                        }
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.accentText)
                    }
                }
                .task {
                    await store.loadIfNeeded()
                }
        }
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.statusState {
        case .idle,
            .loading:
            ObserveLoadingView(title: "Checking GitHub status…")

        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: serverURL,
                onRetry: {
                    Task { await store.load() }
                }
            )

        case .loaded(let status):
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    if let banner = store.bannerMessage {
                        bannerCard(banner)
                    }

                    if !status.isAvailableForFiling {
                        unconfiguredServerCard
                    } else {
                        connectionCard(for: status)

                        if status.connected {
                            projectLinkingSection
                        }
                    }
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
                .padding(.bottom, ObserveSpacing.xxl)
            }
            .observeRefreshable {
                await store.load()
            }
        }
    }

    private var unconfiguredServerCard: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(spacing: ObserveSpacing.sm) {
                Image(systemName: "wrench.and.screwdriver")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .accessibilityHidden(true)

                Text("GitHub App not configured")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
            }

            Text(
                "Run \"observe github setup\" on your Observe server to enable GitHub issue filing."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textSecondary)
            .fixedSize(horizontal: false, vertical: true)

            Text("observe github setup")
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.sm)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(ObserveColors.surfaceRecessed)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                .textSelection(.enabled)
        }
        .padding(ObserveSpacing.lg)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func connectionCard(for status: ObserveGitHubStatus) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("CONNECTION")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                connectionMetadataCard(for: status)
                connectionActions(for: status)
            }
        }
    }

    private func connectionMetadataCard(for status: ObserveGitHubStatus) -> some View {
        VStack(spacing: 0) {
            if let activeServerName {
                metadataRow(label: "Server", value: activeServerName, valueColor: ObserveColors.textPrimary)
                dividerLine
            }

            metadataRow(
                label: "Status",
                value: statusSummaryText(for: status),
                valueColor: status.connected ? ObserveColors.severityHealthy : ObserveColors.severityWarning
            )

            if let userLogin = status.userLogin {
                dividerLine
                metadataRow(label: "GitHub user", value: "@\(userLogin)", valueColor: ObserveColors.textPrimary)
            }

            if let accountLogin = status.accountLogin {
                dividerLine
                metadataRow(label: "Installation", value: accountLogin, valueColor: ObserveColors.textPrimary)
            }

            if let appName = status.appName ?? status.appSlug {
                dividerLine
                metadataRow(label: "GitHub App", value: appName, valueColor: ObserveColors.textSecondary)
            }
        }
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    @ViewBuilder
    private func connectionActions(for status: ObserveGitHubStatus) -> some View {
        if !status.connected && status.canConnectViaOAuth {
            connectPrimaryButton
        } else if status.canDisconnect {
            connectedOAuthActionButtons
        }
    }

    private var connectPrimaryButton: some View {
        Button {
            Task { await store.connectGitHub(mode: .install) }
        } label: {
            HStack(spacing: ObserveSpacing.sm) {
                if store.isConnecting {
                    ProgressView()
                        .tint(ObserveColors.textOnAccent)
                } else {
                    Image(systemName: "link")
                }
                Text(store.isConnecting ? "Connecting GitHub…" : "Connect GitHub")
                    .font(ObserveTypography.bodySemibold)
            }
            .foregroundStyle(ObserveColors.textOnAccent)
            .frame(maxWidth: .infinity)
            .frame(minHeight: 46)
            .background(ObserveColors.accent)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(store.isConnecting)
    }

    private var connectedOAuthActionButtons: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Button {
                Task { await store.connectGitHub(mode: .install) }
            } label: {
                Text(store.isConnecting ? "Connecting…" : "Manage Access")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 42)
                    .background(ObserveColors.surfaceControl)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(store.isConnecting || store.isDisconnecting)

            Button {
                Task { await store.disconnectGitHub() }
            } label: {
                Text(store.isDisconnecting ? "Disconnecting…" : "Disconnect")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.severityCritical)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 42)
                    .background(ObserveColors.severityCriticalSurface)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(store.isConnecting || store.isDisconnecting)
        }
    }
}
