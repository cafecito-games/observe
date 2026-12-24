// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Bottom-docked confirmation banner allowing the user to undo a recent optimistic status change.
@MainActor
internal struct IssueUndoBannerView: View {
    let banner: IssueUndoBanner
    let onUndo: () -> Void
    let onDismiss: () -> Void

    var body: some View {
        HStack(spacing: ObserveSpacing.md) {
            Image(systemName: banner.action.systemImage)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.severityHealthy)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(banner.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(banner.subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Button("Undo", action: onUndo)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.accentSurface)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .stroke(ObserveColors.accentBorder, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                .buttonStyle(.plain)

            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss undo banner")
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderStrong, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .contain)
    }
}

/// Error banner surfaced when an optimistic status mutation fails and the row is rolled back.
@MainActor
internal struct IssueMutationErrorBannerView: View {
    let banner: IssueMutationErrorBanner
    let onDismiss: () -> Void
    let onReenroll: (() -> Void)?

    var body: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveSeverity.critical.color)
                .padding(.top, ObserveSpacing.xxs)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(banner.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(banner.message)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)

                if banner.error.requiresReenrollment, let onReenroll {
                    Button("Re-enrol server", action: onReenroll)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveSeverity.critical.color)
                        .buttonStyle(.plain)
                        .padding(.top, ObserveSpacing.xxs)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss error banner")
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveSeverity.critical.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveSeverity.critical.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .contain)
    }
}

/// Footer row rendered beneath the issues list for pagination progress, pagination errors, or swipe hints.
@MainActor
internal struct IssueListFooterView: View {
    let isLoadingMore: Bool
    let paginationError: ObserveError?
    let hasMore: Bool
    let status: IssueStatus
    let serverURL: URL
    let onRetryLoadMore: () -> Void

    var body: some View {
        if isLoadingMore {
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                    .controlSize(.small)
                    .tint(ObserveColors.accent)
                Text("Loading more issues…")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, ObserveSpacing.lg)
        } else if let paginationError {
            VStack(spacing: ObserveSpacing.xs) {
                Text(
                    paginationError.presentationGuidance(
                        serverURL: serverURL,
                        context: .authenticatedRequest
                    ).title
                )
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)

                Button("Retry loading more", action: onRetryLoadMore)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, ObserveSpacing.lg)
        } else if !hasMore {
            Text(footerHintText)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
                .frame(maxWidth: .infinity)
                .padding(.vertical, ObserveSpacing.md)
        }
    }

    private var footerHintText: String {
        #if os(macOS)
            switch status {
            case .unresolved:
                return "Right-click a row to resolve or ignore"
            case .resolved:
                return "Right-click a row to reopen or ignore"
            case .ignored:
                return "Right-click a row to reopen or resolve"
            }
        #else
            switch status {
            case .unresolved:
                return "Swipe a row to resolve or ignore"
            case .resolved:
                return "Swipe a row to reopen or ignore"
            case .ignored:
                return "Swipe a row to reopen or resolve"
            }
        #endif
    }
}
