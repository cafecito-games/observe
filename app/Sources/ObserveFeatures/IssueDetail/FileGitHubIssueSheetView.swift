// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Confirmation and inline-onboarding sheet for filing a diagnostic-backed GitHub issue from
/// ``IssueDetailView``.
@MainActor
public struct FileGitHubIssueSheetView: View {
    @State internal var store: FileGitHubIssueStore
    internal let serverURL: URL?
    internal let onDismiss: () -> Void

    public init(
        store: FileGitHubIssueStore,
        serverURL: URL? = nil,
        onDismiss: @escaping () -> Void
    ) {
        self._store = State(initialValue: store)
        self.serverURL = serverURL
        self.onDismiss = onDismiss
    }

    public var body: some View {
        NavigationStack {
            contentBody
                .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
                .navigationTitle("File GitHub Issue")
                .observeNavigationTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(isTerminalPhase ? "Done" : "Cancel") {
                            onDismiss()
                        }
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textSecondary)
                    }
                }
                .task {
                    await store.load()
                }
        }
        .observeSheetSizing(.gitHubIssue, showDragIndicatorOnIOS: false)
    }

    private var isTerminalPhase: Bool {
        switch store.phase {
        case .filed,
            .alreadyLinked,
            .serverNotConfigured:
            return true
        case .loading,
            .needsConnection,
            .needsRepoLink,
            .readyToFile,
            .failed:
            return false
        }
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.phase {
        case .loading:
            ObserveLoadingView(title: "Preparing diagnostic report…")

        case .serverNotConfigured:
            ScrollView {
                unconfiguredServerView
                    .padding(.horizontal, ObserveSpacing.xl)
                    .padding(.top, ObserveSpacing.lg)
            }

        case .needsConnection:
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    bannerIfPresent
                    connectGitHubView
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
            }

        case .needsRepoLink:
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    bannerIfPresent
                    inlineRepoLinkView
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
                .padding(.bottom, ObserveSpacing.xxl)
            }

        case .readyToFile:
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                    bannerIfPresent
                    filingFormView
                }
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.lg)
                .padding(.bottom, ObserveSpacing.xxl)
            }

        case .filed(let link):
            ScrollView {
                filedOutcomeView(
                    iconName: "checkmark.circle.fill",
                    iconColor: ObserveColors.severityHealthy,
                    title: "GitHub issue filed",
                    subtitle: "Diagnostic report attached and linked to this Observe issue.",
                    links: [link]
                )
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.xl)
            }

        case .alreadyLinked(let links):
            ScrollView {
                filedOutcomeView(
                    iconName: "link.circle.fill",
                    iconColor: ObserveColors.accent,
                    title: "Already linked on GitHub",
                    subtitle: "A GitHub issue is already linked to this Observe issue group.",
                    links: links
                )
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.xl)
            }

        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: serverURL,
                onRetry: {
                    Task { await store.load() }
                }
            )
        }
    }

    @ViewBuilder
    private var bannerIfPresent: some View {
        if let banner = store.bannerMessage {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.severityCritical)
                    .accessibilityHidden(true)

                Text(banner.text)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)

                Button {
                    store.dismissBanner()
                } label: {
                    Image(systemName: "xmark")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
            }
            .padding(ObserveSpacing.md)
            .background(ObserveColors.severityCriticalSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
    }

    private var unconfiguredServerView: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("GitHub App not configured")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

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
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var connectGitHubView: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("Connect GitHub to file issues")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Text(
                "Sign in with GitHub once to grant repository access and file diagnostic-backed "
                    + "issues straight from Observe."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textSecondary)
            .fixedSize(horizontal: false, vertical: true)

            Button {
                Task { await store.connectGitHub() }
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
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}
