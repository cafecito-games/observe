// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Action offered by ``LogsEmptyStatePresentation`` when the logs list is empty.
public enum LogsEmptyStateAction: Sendable, Equatable {
    case loadOlderPage
    case clearFilters
}

/// Pure presentation model for the empty state of ``LogsView``.
public struct LogsEmptyStatePresentation: Sendable, Equatable {
    public let systemImage: String
    public let title: String
    public let subtitle: String
    public let actionTitle: String?
    public let action: LogsEmptyStateAction?
    public let isLoadingMore: Bool

    public init(
        systemImage: String,
        title: String,
        subtitle: String,
        actionTitle: String?,
        action: LogsEmptyStateAction?,
        isLoadingMore: Bool = false
    ) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
        self.actionTitle = actionTitle
        self.action = action
        self.isLoadingMore = isLoadingMore
    }
}

/// Status pill (`TAILING`, `PAUSED`, `RECONNECTING`, `WINDOW`, `DISCONNECTED`) matching `Logs.html`.
@MainActor
internal struct LogTailStatusPillView: View {
    private let store: LogTailStore
    private let onTap: () -> Void

    internal init(store: LogTailStore, onTap: @escaping () -> Void) {
        self.store = store
        self.onTap = onTap
    }

    internal var body: some View {
        let presentation = statusPresentation
        Button(action: onTap) {
            HStack(spacing: ObserveSpacing.xs + 2) {
                Circle()
                    .fill(presentation.dotColor)
                    .frame(width: 6, height: 6)

                Text(presentation.label)
                    .font(ObserveTypography.microLabel)
                    .tracking(0.5)
                    .foregroundStyle(presentation.foreground)
            }
            .padding(.horizontal, ObserveSpacing.md - 1)
            .padding(.vertical, ObserveSpacing.xs + 2)
            .background(presentation.background)
            .overlay(Capsule().stroke(presentation.border, lineWidth: 1))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(presentation.accessibilityLabel)
    }

    private var statusPresentation: StatusPillPresentation {
        if case .reconnecting = store.streamState {
            return StatusPillPresentation(
                label: "RECONNECTING",
                dotColor: ObserveColors.severityWarning,
                foreground: ObserveColors.severityWarning,
                background: ObserveColors.severityWarningSurface,
                border: ObserveColors.severityWarningBorder,
                accessibilityLabel: "Reconnecting to live log tail. Tap to retry immediately."
            )
        }

        if case .failed = store.streamState {
            return StatusPillPresentation(
                label: "DISCONNECTED",
                dotColor: ObserveColors.severityCritical,
                foreground: ObserveColors.severityCritical,
                background: ObserveColors.severityCriticalSurface,
                border: ObserveColors.severityCriticalBorder,
                accessibilityLabel: "Live log tail disconnected."
            )
        }

        if store.streamState == .stopped && !store.filter.supportsLiveTail() {
            return StatusPillPresentation(
                label: "WINDOW",
                dotColor: ObserveColors.textMuted,
                foreground: ObserveColors.textSecondary,
                background: ObserveColors.surfaceCard,
                border: ObserveColors.borderDefault,
                accessibilityLabel: "Viewing historical time window. Tap to switch to live tail."
            )
        }

        if store.isPaused {
            let suffix = store.pendingBufferedCount > 0 ? " +\(store.pendingBufferedCount)" : ""
            return StatusPillPresentation(
                label: "PAUSED\(suffix)",
                dotColor: ObserveColors.accent,
                foreground: ObserveColors.accentText,
                background: ObserveColors.accentSurface,
                border: ObserveColors.accentBorder,
                accessibilityLabel: "Live log tail paused. Tap to resume."
            )
        }

        return StatusPillPresentation(
            label: "TAILING",
            dotColor: ObserveColors.severityCritical,
            foreground: ObserveColors.severityCritical,
            background: ObserveColors.severityCriticalSurface,
            border: ObserveColors.severityCriticalBorder,
            accessibilityLabel: "Live log tailing active. Tap to pause."
        )
    }
}

/// Inline status banner shown above the histogram during transient reconnection or non-blocking
/// tail errors while preserving all already-loaded log rows on screen.
@MainActor
internal struct LogStreamStatusBannerView: View {
    private let store: LogTailStore
    private let onReconnect: () -> Void
    private let onReenroll: (ObserveError) -> Void

    internal init(
        store: LogTailStore,
        onReconnect: @escaping () -> Void,
        onReenroll: @escaping (ObserveError) -> Void
    ) {
        self.store = store
        self.onReconnect = onReconnect
        self.onReenroll = onReenroll
    }

    @ViewBuilder
    internal var body: some View {
        switch store.streamState {
        case .reconnecting(let attempt, let nextRetryDelay):
            reconnectingBanner(attempt: attempt, nextRetryDelay: nextRetryDelay)
        case .failed(let error) where !store.records.isEmpty:
            streamFailureBanner(error: error)
        default:
            EmptyView()
        }
    }

    private func reconnectingBanner(attempt: Int, nextRetryDelay: TimeInterval) -> some View {
        let retrySeconds = Int(nextRetryDelay.rounded(.up))
        let message = "Reconnecting (attempt \(attempt), retrying in \(retrySeconds)s) · existing logs preserved"
        return HStack(spacing: ObserveSpacing.sm) {
            ProgressView()
                .controlSize(.small)
                .tint(ObserveColors.severityWarning)

            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.severityWarning)
                .frame(maxWidth: .infinity, alignment: .leading)

            Button("Retry", action: onReconnect)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.severityWarning)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private func streamFailureBanner(error: ObserveError) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.caption)
                .foregroundStyle(ObserveColors.severityCritical)

            Text(error.errorDescription ?? "Live tail disconnected.")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.severityCritical)
                .lineLimit(2)
                .frame(maxWidth: .infinity, alignment: .leading)

            if error.requiresReenrollment {
                Button("Re-enrol") {
                    onReenroll(error)
                }
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.severityCritical)
            } else if error.isRetryable {
                Button("Retry", action: onReconnect)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.severityCritical)
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.severityCriticalSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}

private struct StatusPillPresentation {
    let label: String
    let dotColor: Color
    let foreground: Color
    let background: Color
    let border: Color
    let accessibilityLabel: String
}

/// Footer row offering keyset pagination for older historical logs.
@MainActor
internal struct LogLoadMoreFooterView: View {
    private let isLoading: Bool
    private let onLoadMore: () -> Void

    internal init(isLoading: Bool, onLoadMore: @escaping () -> Void) {
        self.isLoading = isLoading
        self.onLoadMore = onLoadMore
    }

    internal var body: some View {
        HStack {
            Spacer()
            if isLoading {
                ProgressView()
                    .controlSize(.small)
                    .tint(ObserveColors.accent)
            } else {
                Button("Load older logs", action: onLoadMore)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
            }
            Spacer()
        }
        .padding(.vertical, ObserveSpacing.md)
        .overlay(alignment: .top) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
    }
}

/// Active live-streaming footer cursor matching `Logs.html`.
@MainActor
internal struct LogStreamingFooterView: View {
    internal var body: some View {
        HStack(spacing: ObserveSpacing.xs + 3) {
            Text("streaming")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.severityHealthy)
            Rectangle()
                .fill(ObserveColors.severityHealthy)
                .frame(width: 7, height: 12)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.vertical, ObserveSpacing.md)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Live streaming active")
    }
}

/// Floating Jump-to-live button shown when scrolled away from live or paused.
@MainActor
internal struct LogJumpToLiveButton: View {
    private let pendingCount: Int
    private let onTap: () -> Void

    internal init(pendingCount: Int, onTap: @escaping () -> Void) {
        self.pendingCount = pendingCount
        self.onTap = onTap
    }

    internal var body: some View {
        let label = pendingCount > 0 ? "Jump to live (+\(pendingCount))" : "Jump to live"
        Button(action: onTap) {
            HStack(spacing: ObserveSpacing.xs + 2) {
                Image(systemName: "arrow.up.to.line")
                    .font(.caption.weight(.bold))
                Text(label)
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.textOnAccent)
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.sm)
            .background(ObserveColors.accent)
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}
