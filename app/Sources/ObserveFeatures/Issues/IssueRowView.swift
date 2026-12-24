// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Single issue row matching the Observe Issues screen layout: severity dot, title, monospaced
/// service/culprit subtitle, formatted event count and relative timestamp metadata, and a compact
/// 24-hour event-rate sparkline rendered via ``ObserveChart/sparkline``.
@MainActor
public struct IssueRowView: View {
    public let issue: IssueGroup
    public let sparklineState: IssueSparklineState?
    public let referenceDate: Date
    private let onSelect: () -> Void

    private static let severityDotSize: CGFloat = 7
    private static let sparklineWidth: CGFloat = 58
    private static let sparklineHeight: CGFloat = 26

    public init(
        issue: IssueGroup,
        sparklineState: IssueSparklineState?,
        referenceDate: Date = Date(),
        onSelect: @escaping () -> Void
    ) {
        self.issue = issue
        self.sparklineState = sparklineState
        self.referenceDate = referenceDate
        self.onSelect = onSelect
    }

    private var severity: ObserveSeverity {
        IssuePresentation.severity(for: issue.level)
    }

    private var serviceAndCulprit: String? {
        IssuePresentation.serviceAndCulpritSubtitle(for: issue)
    }

    private var metadataLine: String {
        IssuePresentation.metadataSummary(for: issue, relativeTo: referenceDate)
    }

    private var gitHubBadgeText: String? {
        IssuePresentation.gitHubBadgeText(for: issue)
    }

    public var body: some View {
        Button(action: onSelect) {
            HStack(alignment: .top, spacing: ObserveSpacing.md) {
                Circle()
                    .fill(severity.color)
                    .frame(width: Self.severityDotSize, height: Self.severityDotSize)
                    .padding(.top, 5)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(issue.title)
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)

                    if let serviceAndCulprit {
                        Text(serviceAndCulprit)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }

                    HStack(spacing: ObserveSpacing.sm) {
                        Text(metadataLine)
                            #if os(macOS)
                                .font(ObserveTypography.bodySecondary)
                            #else
                                .font(ObserveTypography.caption)
                            #endif
                            .foregroundStyle(ObserveColors.textSecondary)
                            .lineLimit(1)

                        if let gitHubBadgeText {
                            HStack(spacing: ObserveSpacing.xxs) {
                                Image(systemName: "link")
                                    .font(ObserveTypography.microLabel)
                                Text(gitHubBadgeText)
                                    .font(ObserveTypography.codeCompact)
                            }
                            .foregroundStyle(ObserveColors.accentText)
                            .padding(.horizontal, ObserveSpacing.xs + ObserveSpacing.xxs)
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
                    #if !os(macOS)
                        .padding(.top, ObserveSpacing.xxs)
                    #endif
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                sparklineAccessory
                    .frame(width: Self.sparklineWidth, height: Self.sparklineHeight)
                    .padding(.top, ObserveSpacing.xs)
            }
            .padding(.horizontal, ObserveSpacing.xl)
            #if os(macOS)
                .padding(.vertical, ObserveSpacing.sm)
            #else
                .padding(.vertical, ObserveSpacing.md)
            #endif
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
        .accessibilityHint("Opens issue details. Swipe left for triage actions.")
    }

    @ViewBuilder
    private var sparklineAccessory: some View {
        switch sparklineState {
        case .loaded(let series):
            ObserveChart.sparkline(
                points: series.points,
                color: severity.color,
                unit: .count,
                timeRange: series.timeRange,
                accessibilityTitle: "\(issue.title) 24-hour event rate",
                height: Self.sparklineHeight
            )
        case .loading,
            .none:
            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                .fill(ObserveColors.surfaceTrack)
                .frame(width: Self.sparklineWidth, height: ObserveSpacing.xs)
                .frame(width: Self.sparklineWidth, height: Self.sparklineHeight, alignment: .center)
                .accessibilityHidden(true)
        case .failed:
            Rectangle()
                .fill(ObserveColors.borderDefault)
                .frame(width: Self.sparklineWidth, height: 1)
                .frame(width: Self.sparklineWidth, height: Self.sparklineHeight, alignment: .center)
                .accessibilityHidden(true)
        }
    }

    private var accessibilitySummary: String {
        var parts = [
            "\(issue.level.rawValue) issue",
            issue.title,
        ]
        if let serviceAndCulprit {
            parts.append(serviceAndCulprit)
        }
        parts.append(metadataLine)
        if let firstLink = issue.gitHubIssues.first {
            parts.append("linked to GitHub \(firstLink.reference)")
        }
        return parts.joined(separator: ", ")
    }
}
