// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension GitHubIntegrationSettingsView {
    private struct BannerStyle {
        let iconName: String
        let foreground: Color
        let background: Color
        let border: Color
    }

    internal var projectLinkingSection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text("PROJECT REPOSITORY")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            if store.projects.isEmpty {
                Text("No Observe projects were returned by this server.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            } else {
                projectSelectorHeader

                if let currentLink = store.projectLink {
                    currentLinkSummaryRow(currentLink)
                }

                GitHubRepositoryPickerView(
                    searchText: $store.repositorySearchText,
                    repositoriesState: store.repositoriesState,
                    filteredRepositories: store.filteredRepositories,
                    selectedFullName: store.selectedRepositoryFullName,
                    onSelect: { repository in
                        store.selectRepository(repository)
                    },
                    onRetry: {
                        Task { await store.reloadRepositories() }
                    }
                )

                defaultLabelsField
                saveRepositoryLinkButton
            }
        }
    }

    @ViewBuilder
    private var projectSelectorHeader: some View {
        if store.projects.count > 1 {
            projectSelectorRow
        } else if let project = store.selectedProject {
            HStack {
                Text("Project")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                Spacer()
                Text(project.slug)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
            .background(ObserveColors.surfaceCard)
            .overlay(cardBorder)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    private var saveRepositoryLinkButton: some View {
        Button {
            Task { await store.saveProjectLink() }
        } label: {
            HStack(spacing: ObserveSpacing.sm) {
                if store.isSavingProjectLink {
                    ProgressView()
                        .tint(ObserveColors.textOnAccent)
                }
                Text(store.isSavingProjectLink ? "Saving…" : "Save Repository Link")
                    .font(ObserveTypography.bodySemibold)
            }
            .foregroundStyle(ObserveColors.textOnAccent)
            .frame(maxWidth: .infinity)
            .frame(minHeight: 46)
            .background(store.canSaveProjectLink ? ObserveColors.accent : ObserveColors.surfaceTrack)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!store.canSaveProjectLink)
    }

    private var projectSelectorRow: some View {
        HStack {
            Text("Observe project")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)

            Spacer()

            Menu {
                ForEach(store.projects) { project in
                    Button {
                        Task { await store.selectProject(project.id) }
                    } label: {
                        if project.id == store.selectedProject?.id {
                            Label(project.slug, systemImage: "checkmark")
                        } else {
                            Text(project.slug)
                        }
                    }
                }
            } label: {
                HStack(spacing: ObserveSpacing.xs) {
                    Text(store.selectedProject?.slug ?? "Select project")
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                    Image(systemName: "chevron.up.chevron.down")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            .disabled(store.isSavingProjectLink || store.isRemovingProjectLink)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
        .background(ObserveColors.surfaceCard)
        .overlay(cardBorder)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private func currentLinkSummaryRow(_ link: ObserveProjectGitHubLink) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text("LINKED REPOSITORY")
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)

                Text(link.repo)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.severityHealthy)
            }

            Spacer(minLength: ObserveSpacing.sm)

            Button {
                Task { await store.removeProjectLink() }
            } label: {
                Text(store.isRemovingProjectLink ? "Unlinking…" : "Unlink")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.severityCritical)
            }
            .buttonStyle(.plain)
            .disabled(store.isRemovingProjectLink || store.isSavingProjectLink)
        }
        .padding(ObserveSpacing.md)
        .background(ObserveColors.severityHealthySurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityHealthyBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var defaultLabelsField: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("Default labels (optional, comma-separated)")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)

            TextField("bug, production", text: $store.defaultLabelsText)
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
                .background(ObserveColors.surfaceControl)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }

    internal func bannerCard(_ banner: GitHubBannerMessage) -> some View {
        let style = bannerStyle(for: banner.kind)
        return HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Image(systemName: style.iconName)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(style.foreground)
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
            .accessibilityLabel("Dismiss message")
        }
        .padding(ObserveSpacing.md)
        .background(style.background)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(style.border, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func bannerStyle(for kind: GitHubBannerMessage.Kind) -> BannerStyle {
        switch kind {
        case .success:
            return BannerStyle(
                iconName: "checkmark.circle.fill",
                foreground: ObserveColors.severityHealthy,
                background: ObserveColors.severityHealthySurface,
                border: ObserveColors.severityHealthyBorder
            )
        case .info:
            return BannerStyle(
                iconName: "info.circle.fill",
                foreground: ObserveColors.accentText,
                background: ObserveColors.accentSurface,
                border: ObserveColors.accentBorder
            )
        case .error:
            return BannerStyle(
                iconName: "exclamationmark.triangle.fill",
                foreground: ObserveColors.severityCritical,
                background: ObserveColors.severityCriticalSurface,
                border: ObserveColors.severityCriticalBorder
            )
        }
    }

    internal func statusSummaryText(for status: ObserveGitHubStatus) -> String {
        if status.mode == .pat {
            return "Connected (Server PAT)"
        }
        return status.connected ? "Connected" : "Not connected"
    }

    internal func metadataRow(label: String, value: String, valueColor: Color) -> some View {
        HStack(spacing: ObserveSpacing.md) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)

            Spacer(minLength: ObserveSpacing.sm)

            Text(value)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(valueColor)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
    }

    internal var dividerLine: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    internal var cardBorder: some View {
        RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            .stroke(ObserveColors.borderDefault, lineWidth: 1)
    }
}
