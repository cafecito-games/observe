// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Issue detail header displaying severity eyebrow, title, subtitle, and monospaced service metadata.
@MainActor
internal struct IssueDetailHeaderView: View {
    let header: IssueDetailHeaderModel

    private static let statusDotSize: CGFloat = 7

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.sm) {
                Circle()
                    .fill(header.severity.color)
                    .frame(width: Self.statusDotSize, height: Self.statusDotSize)
                    .accessibilityHidden(true)

                Text(header.eyebrowText)
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(header.severity.color)
            }

            Text(header.headline)
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, ObserveSpacing.xxs)

            if let subtitle = header.subtitle {
                Text(subtitle)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let metadataLine = header.metadataLine {
                Text(metadataLine)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, ObserveSpacing.xxs)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Primary triage action row: Resolve / Ignore / Reopen status buttons plus the bookmark toggle.
@MainActor
internal struct IssueDetailActionBarView: View {
    let status: IssueStatus
    let isBookmarked: Bool
    let isMutatingStatus: Bool
    let onStatusAction: (IssueStatusAction) -> Void
    let onToggleBookmark: () -> Void

    private static let buttonHeight: CGFloat = 44

    var body: some View {
        let actions = IssueStatusAction.availableActions(for: status)

        HStack(spacing: ObserveSpacing.sm) {
            ForEach(actions, id: \.self) { action in
                statusButton(for: action)
            }

            bookmarkButton
        }
    }

    private func statusButton(for action: IssueStatusAction) -> some View {
        let style = buttonStyle(for: action)
        return Button {
            onStatusAction(action)
        } label: {
            Text(action.buttonTitle)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(style.foreground)
                .frame(maxWidth: .infinity)
                .frame(minHeight: Self.buttonHeight)
                .background(style.background)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(style.border, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(isMutatingStatus)
        .opacity(isMutatingStatus ? 0.7 : 1)
        .accessibilityLabel("\(action.buttonTitle) issue")
    }

    private var bookmarkButton: some View {
        Button(action: onToggleBookmark) {
            Image(systemName: isBookmarked ? "bookmark.fill" : "bookmark")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(isBookmarked ? ObserveColors.accent : ObserveColors.textPrimary)
                .frame(width: Self.buttonHeight, height: Self.buttonHeight)
                .background(isBookmarked ? ObserveColors.accentSurface : ObserveColors.surfaceControl)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(
                            isBookmarked ? ObserveColors.accentBorder : ObserveColors.borderStrong,
                            lineWidth: 1
                        )
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(isBookmarked ? "Remove bookmark" : "Bookmark issue")
        .accessibilityValue(isBookmarked ? "Bookmarked" : "Not bookmarked")
    }

    private struct StatusButtonStyle {
        let foreground: Color
        let background: Color
        let border: Color
    }

    private func buttonStyle(for action: IssueStatusAction) -> StatusButtonStyle {
        switch action {
        case .resolve:
            return StatusButtonStyle(
                foreground: ObserveColors.severityHealthy,
                background: ObserveColors.severityHealthySurface,
                border: ObserveColors.severityHealthyBorder
            )
        case .ignore:
            return StatusButtonStyle(
                foreground: ObserveColors.textPrimary,
                background: ObserveColors.surfaceControl,
                border: ObserveColors.borderStrong
            )
        case .reopen:
            return StatusButtonStyle(
                foreground: ObserveColors.accentText,
                background: ObserveColors.accentSurface,
                border: ObserveColors.accentBorder
            )
        }
    }
}

/// Three-tile counts strip presenting total events, first seen, and last seen.
@MainActor
internal struct IssueDetailCountsStripView: View {
    let counts: IssueDetailCounts

    var body: some View {
        HStack(spacing: ObserveSpacing.sm) {
            statTile(title: "EVENTS", value: counts.totalEventsText)
            statTile(title: "FIRST SEEN", value: counts.firstSeenText)
            statTile(title: "LAST SEEN", value: counts.lastSeenText)
        }
    }

    private func statTile(title: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(title)
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)

            Text(value)
                .font(ObserveTypography.statValue)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(title.lowercased()), \(value)")
    }
}

/// 24-hour events-per-hour histogram section rendered through ``ObserveChart/histogram``.
@MainActor
internal struct IssueDetailEventRateSectionView: View {
    let series: IssueEventRateSeries

    private static let chartHeight: CGFloat = 68

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(alignment: .firstTextBaseline) {
                Text("EVENTS PER HOUR")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)

                Spacer(minLength: ObserveSpacing.sm)

                Text("last 24h")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            ObserveChart.histogram(
                buckets: series.buckets,
                unit: .count,
                timeRange: series.timeRange,
                showAxes: false,
                accessibilityTitle: chartAccessibilityTitle,
                height: Self.chartHeight
            )
        }
    }

    private var chartAccessibilityTitle: String {
        if series.hasRecentRise {
            return "Events per hour over the last 24 hours, recent rise peaking at \(series.peakHourlyCount) per hour"
        }
        return "Events per hour over the last 24 hours"
    }
}
