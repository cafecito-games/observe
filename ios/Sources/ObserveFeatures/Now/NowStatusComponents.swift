// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Truthful refresh/polling indicator badge in the Now screen header.
///
/// Animates ONLY while a real refresh request is in flight (`.refreshing`); never pulses
/// unconditionally when idle or steady-state live.
@MainActor
internal struct NowLiveIndicatorBadge: View {
    let state: NowLiveIndicatorState
    let hasFiringAlerts: Bool

    var body: some View {
        HStack(spacing: ObserveSpacing.xs + ObserveSpacing.xxs) {
            indicatorSymbol
            Text(state.label)
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state.accessibilityLabel)
    }

    @ViewBuilder
    private var indicatorSymbol: some View {
        switch state {
        case .refreshing:
            ProgressView()
                .controlSize(.mini)
                .tint(ObserveColors.accent)
        case .live:
            Circle()
                .fill(hasFiringAlerts ? ObserveColors.severityCritical : ObserveColors.severityHealthy)
                .frame(width: 7, height: 7)
        case .paused,
            .idle:
            Circle()
                .fill(ObserveColors.severityNeutral)
                .frame(width: 7, height: 7)
        case .error:
            Circle()
                .fill(ObserveColors.severityWarning)
                .frame(width: 7, height: 7)
        }
    }
}

/// Three-tile summary strip displaying Firing, Pending, and Healthy alert rule counts.
@MainActor
internal struct NowSummaryStrip: View {
    let counts: NowSummaryCounts

    var body: some View {
        HStack(spacing: ObserveSpacing.sm) {
            summaryTile(
                title: "FIRING",
                count: counts.firing,
                valueColor: counts.firing > 0 ? ObserveColors.severityCritical : ObserveColors.textSecondary
            )
            summaryTile(
                title: "PENDING",
                count: counts.pending,
                valueColor: counts.pending > 0 ? ObserveColors.severityWarning : ObserveColors.textSecondary
            )
            summaryTile(
                title: "HEALTHY",
                count: counts.healthy,
                valueColor: ObserveColors.severityHealthy
            )
        }
    }

    private func summaryTile(title: String, count: Int, valueColor: Color) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(title)
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            Text("\(count)")
                .font(ObserveTypography.summaryCount)
                .foregroundStyle(valueColor)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(title.capitalized): \(count)")
    }
}

/// Deliberate, calm empty state rendered when no alerts are currently firing.
@MainActor
internal struct NowHealthyEmptyStateCard: View {
    let counts: NowSummaryCounts

    var body: some View {
        ObserveEmptyStateView(
            systemImage: counts.pending > 0 ? "clock.badge.checkmark" : "checkmark.shield",
            title: title,
            subtitle: subtitle
        )
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(
                    counts.pending > 0 ? ObserveColors.borderDefault : ObserveColors.severityHealthyBorder,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var title: String {
        if counts.pending > 0 {
            return "No firing alerts"
        }
        return "All systems healthy"
    }

    private var subtitle: String {
        if counts.total == 0 {
            return "No alert rules are currently configured on this server."
        }
        if counts.pending > 0 {
            let pendingWord = counts.pending == 1 ? "rule is" : "rules are"
            return "\(counts.pending) \(pendingWord) pending evaluation and \(counts.healthy) healthy."
        }
        let ruleWord = counts.healthy == 1 ? "rule" : "rules"
        return "\(counts.healthy) \(ruleWord) within threshold. Nothing requires attention right now."
    }
}

/// Inline warning banner shown when a background or manual refresh fails while stale alert data
/// remains visible so on-call responders do not lose sight of active firing rules.
@MainActor
internal struct NowInlineRefreshErrorBanner: View {
    let error: ObserveError
    let serverURL: URL?
    let onRetry: () -> Void

    var body: some View {
        let guidance = error.presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(guidance.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text("Showing last evaluated snapshot.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if guidance.isRetryable {
                Button("Retry", action: onRetry)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}
