// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete read-only SwiftUI renderer for the `issue_list` dashboard widget.
///
/// Renders ranked ``IssueGroup`` rows with per-row 24-hour event-rate sparklines supplied by
/// ``DashboardStore``, isolating sparkline failures per row and routing row taps to Issue Detail
/// with the active board time range.
@MainActor
public struct DashboardIssueListWidgetView: View {
    public let presentation: DashboardIssueListPresentation
    public let effectiveTimeRange: TimeRange
    public let presentationMode: DashboardPresentationMode
    private let onSelectIssue: (String) -> Void

    private static let sparklineWidth: CGFloat = 52
    private static let sparklineHeight: CGFloat = 24

    public init(
        presentation: DashboardIssueListPresentation,
        effectiveTimeRange: TimeRange,
        presentationMode: DashboardPresentationMode = .viewer,
        onSelectIssue: @escaping (String) -> Void
    ) {
        self.presentation = presentation
        self.effectiveTimeRange = effectiveTimeRange
        self.presentationMode = presentationMode
        self.onSelectIssue = onSelectIssue
    }

    public var body: some View {
        if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "checkmark.circle",
                title: presentation.emptyTitle,
                subtitle: presentation.emptySubtitle
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(presentation.rows) { row in
                    issueRowButton(row)
                }

                if let boundedOrderCaption = presentation.boundedOrderCaption {
                    Text(boundedOrderCaption)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .padding(.top, ObserveSpacing.xxs)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func issueRowButton(_ row: DashboardIssueListRow) -> some View {
        Button {
            onSelectIssue(row.groupID)
        } label: {
            issueRowBody(row)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(row.accessibilityLabel)
        .accessibilityHint("Opens issue detail for \(effectiveTimeRange.shortLabel)")
    }

    private func issueRowBody(_ row: DashboardIssueListRow) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Circle()
                .fill(row.severity.color)
                .frame(width: 7, height: 7)
                .padding(.top, 6)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(row.title)
                    .font(presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)

                if let serviceAndCulprit = row.serviceAndCulprit {
                    Text(serviceAndCulprit)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }

                metadataRow(for: row)

                if let firstSeenSummary = row.firstSeenSummary {
                    Text(firstSeenSummary)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            sparklineView(for: row)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.sm)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .contentShape(Rectangle())
    }

    private func metadataRow(for row: DashboardIssueListRow) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(row.levelBadgeLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(
                    row.severity == .neutral ? ObserveColors.textSecondary : row.severity.color
                )

            Text("·")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            Text(row.metadataSummary)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)

            if let gitHubBadgeText = row.gitHubBadgeText {
                HStack(spacing: ObserveSpacing.xxs) {
                    Image(systemName: "link")
                        .font(ObserveTypography.microLabel)
                    Text(gitHubBadgeText)
                        .font(ObserveTypography.codeCompact)
                }
                .foregroundStyle(ObserveColors.accentText)
                .padding(.horizontal, ObserveSpacing.xs)
                .padding(.vertical, 1)
                .background(ObserveColors.accentSurface)
                .overlay(
                    Capsule()
                        .stroke(ObserveColors.accentBorder, lineWidth: 1)
                )
                .clipShape(Capsule())
                .fixedSize()
            }
        }
    }

    @ViewBuilder
    private func sparklineView(for row: DashboardIssueListRow) -> some View {
        switch row.sparkline {
        case .loaded(let points, let timeRange, _):
            ObserveChart.sparkline(
                points: points,
                color: row.severity.color,
                unit: .count,
                timeRange: timeRange,
                accessibilityTitle: "\(row.title) 24-hour event rate",
                height: Self.sparklineHeight
            )
            .frame(width: Self.sparklineWidth, height: Self.sparklineHeight)
            .padding(.top, ObserveSpacing.xxs)
        case .loading:
            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                .fill(ObserveColors.surfaceTrack)
                .frame(width: Self.sparklineWidth, height: ObserveSpacing.xs)
                .frame(width: Self.sparklineWidth, height: Self.sparklineHeight, alignment: .center)
                .padding(.top, ObserveSpacing.xxs)
                .accessibilityHidden(true)
        case .omitted:
            EmptyView()
        }
    }
}
