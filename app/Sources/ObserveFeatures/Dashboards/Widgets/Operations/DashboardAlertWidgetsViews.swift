// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `alert_status` dashboard widget displaying firing, pending,
/// and healthy rule counts with non-color status/severity cues from the shared board snapshot.
@MainActor
public struct DashboardAlertStatusWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let presentation: DashboardAlertStatusPresentation
    public let presentationMode: DashboardPresentationMode

    public init(
        presentation: DashboardAlertStatusPresentation,
        presentationMode: DashboardPresentationMode = .viewer
    ) {
        self.presentation = presentation
        self.presentationMode = presentationMode
    }

    public var body: some View {
        if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "bell.slash",
                title: presentation.emptyTitle,
                subtitle: presentation.emptySubtitle
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                countsGrid

                if let severitySummary = presentation.severitySummary {
                    HStack(spacing: ObserveSpacing.xs) {
                        Image(
                            systemName: presentation.counts.firing > 0
                                ? "exclamationmark.triangle.fill"
                                : "clock.fill"
                        )
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(presentation.cardSeverity.color)
                        .accessibilityHidden(true)

                        Text(severitySummary)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    @ViewBuilder
    private var countsGrid: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                statusTiles
            }
        } else {
            HStack(spacing: ObserveSpacing.sm) {
                statusTiles
            }
        }
    }

    @ViewBuilder
    private var statusTiles: some View {
        alertCountTile(
            label: "FIRING",
            systemImage: "exclamationmark.triangle.fill",
            count: presentation.counts.firing,
            accentSeverity: presentation.counts.firing > 0 ? .critical : .neutral,
            spokenLabel: "Firing: \(presentation.counts.firing)"
        )
        alertCountTile(
            label: "PENDING",
            systemImage: "clock.fill",
            count: presentation.counts.pending,
            accentSeverity: presentation.counts.pending > 0 ? .warning : .neutral,
            spokenLabel: "Pending: \(presentation.counts.pending)"
        )
        alertCountTile(
            label: "HEALTHY",
            systemImage: "checkmark.circle.fill",
            count: presentation.counts.healthy,
            accentSeverity: presentation.counts.healthy > 0 ? .healthy : .neutral,
            spokenLabel: "Healthy: \(presentation.counts.healthy)"
        )
    }

    private func alertCountTile(
        label: String,
        systemImage: String,
        count: Int,
        accentSeverity: ObserveSeverity,
        spokenLabel: String
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xxs) {
                Image(systemName: systemImage)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(
                        accentSeverity == .neutral ? ObserveColors.textTertiary : accentSeverity.color
                    )
                    .accessibilityHidden(true)

                Text(label)
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(
                        accentSeverity == .neutral ? ObserveColors.textTertiary : accentSeverity.color
                    )
                    .lineLimit(1)
            }

            Text("\(count)")
                .font(
                    presentationMode == .glance
                        ? ObserveTypography.metricHero
                        : ObserveTypography.summaryCount
                )
                .foregroundStyle(
                    accentSeverity == .neutral ? ObserveColors.textSecondary : ObserveColors.textPrimary
                )
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, ObserveSpacing.sm + ObserveSpacing.xxs)
        .padding(.vertical, ObserveSpacing.sm)
        .background(
            accentSeverity == .neutral ? ObserveColors.surfaceRecessed : accentSeverity.surfaceColor
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    accentSeverity == .neutral ? ObserveColors.borderSubtle : accentSeverity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spokenLabel)
    }
}

/// Concrete SwiftUI renderer for the `alert_list` dashboard widget.
///
/// Displays deterministically ordered alert rules with non-color status and severity cues, raw
/// last value/message/duration, and read-only row navigation into Alert Detail using the active
/// board time range.
@MainActor
public struct DashboardAlertListWidgetView: View {
    public let presentation: DashboardAlertListPresentation
    public let effectiveTimeRange: TimeRange
    public let presentationMode: DashboardPresentationMode
    private let onSelectRule: (String) -> Void

    public init(
        presentation: DashboardAlertListPresentation,
        effectiveTimeRange: TimeRange,
        presentationMode: DashboardPresentationMode = .viewer,
        onSelectRule: @escaping (String) -> Void
    ) {
        self.presentation = presentation
        self.effectiveTimeRange = effectiveTimeRange
        self.presentationMode = presentationMode
        self.onSelectRule = onSelectRule
    }

    public var body: some View {
        if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: presentation.emptySystemImage,
                title: presentation.emptyTitle,
                subtitle: presentation.emptySubtitle
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(presentation.rows) { row in
                    alertRowButton(row)
                }

                if let truncationCaption = presentation.truncationCaption {
                    Text(truncationCaption)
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

    private func alertRowButton(_ row: DashboardAlertListRow) -> some View {
        Button {
            onSelectRule(row.id)
        } label: {
            alertRowBody(row)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(row.accessibilityLabel)
        .accessibilityHint("Opens alert detail for \(effectiveTimeRange.shortLabel)")
    }

    private func alertRowBody(_ row: DashboardAlertListRow) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(row.observeSeverity.color)
                .frame(width: 3)
                .padding(.vertical, 2)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text(row.ruleID)
                        .font(presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.middle)

                    Spacer(minLength: ObserveSpacing.xs)

                    statusPill(for: row)
                }

                metadataLine(for: row)

                if let rawMessage = row.rawMessage {
                    Text(rawMessage)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Image(systemName: "chevron.right")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
                .padding(.top, ObserveSpacing.xs)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.sm)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    row.status == .firing ? row.observeSeverity.borderColor : ObserveColors.borderSubtle,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .fixedSize(horizontal: false, vertical: true)
        .contentShape(Rectangle())
    }

    private func statusPill(for row: DashboardAlertListRow) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: row.statusIconName)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .accessibilityHidden(true)

            Text(row.statusBadgeLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.xs + ObserveSpacing.xxs)
        .padding(.vertical, 2)
        .background(row.observeSeverity.surfaceColor)
        .overlay(
            Capsule()
                .stroke(row.observeSeverity.borderColor, lineWidth: 1)
        )
        .clipShape(Capsule())
    }

    private func metadataLine(for row: DashboardAlertListRow) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(row.severityLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)

            Text("·")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            Text(row.durationLabel)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)

            if let formattedLastValue = row.formattedLastValue {
                Text("·")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                Text(formattedLastValue)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
            }

            if let groupKey = row.groupKey {
                Text("·")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                Text(groupKey)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
        .lineLimit(1)
    }
}
