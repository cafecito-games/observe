// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Derived GitHub section state displayed on ``IssueDetailView``.
public enum IssueGitHubActionState: Sendable, Hashable {
    case linked([ObserveIssueGitHubLink])
    case canFile
    case serverNotConfigured
    case unavailable
}

/// Linked GitHub issues card and "File GitHub Issue" action rendered on ``IssueDetailView``.
@MainActor
internal struct IssueDetailGitHubSectionView: View {
    let actionState: IssueGitHubActionState
    let isMutatingStatus: Bool
    let onFileGitHubIssue: () -> Void

    var body: some View {
        switch actionState {
        case .linked(let links):
            linkedIssuesCard(links)
        case .canFile:
            fileIssueButton
        case .serverNotConfigured,
            .unavailable:
            EmptyView()
        }
    }

    private func linkedIssuesCard(_ links: [ObserveIssueGitHubLink]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text(links.count == 1 ? "GITHUB ISSUE" : "GITHUB ISSUES")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            VStack(spacing: 0) {
                ForEach(Array(links.enumerated()), id: \.element.id) { index, link in
                    linkedIssueRow(link)
                    if index + 1 < links.count {
                        Rectangle()
                            .fill(ObserveColors.borderSubtle)
                            .frame(height: 1)
                    }
                }
            }
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
    }

    private func linkedIssueRow(_ link: ObserveIssueGitHubLink) -> some View {
        Link(destination: link.htmlURL) {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                Image(systemName: "link")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .padding(.top, ObserveSpacing.xxs)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(link.reference)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.accentText)
                        .lineLimit(1)
                        .truncationMode(.middle)

                    Text(link.title)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)

                    if let creator = link.createdByLogin {
                        Text("Filed by @\(creator)")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textTertiary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                Image(systemName: "arrow.up.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .padding(.top, ObserveSpacing.xxs)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.md)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Open GitHub issue \(link.reference), \(link.title)")
    }

    private var fileIssueButton: some View {
        Button(action: onFileGitHubIssue) {
            HStack(spacing: ObserveSpacing.sm) {
                Image(systemName: "arrow.up.forward.square")
                    .font(ObserveTypography.bodySemibold)
                    .accessibilityHidden(true)

                Text("File GitHub Issue")
                    .font(ObserveTypography.bodySemibold)

                Spacer()

                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
            }
            .foregroundStyle(ObserveColors.accentText)
            .padding(.horizontal, ObserveSpacing.md)
            .frame(minHeight: 44)
            .background(ObserveColors.accentSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(isMutatingStatus)
        .opacity(isMutatingStatus ? 0.65 : 1)
        .accessibilityLabel("File GitHub issue")
    }
}
