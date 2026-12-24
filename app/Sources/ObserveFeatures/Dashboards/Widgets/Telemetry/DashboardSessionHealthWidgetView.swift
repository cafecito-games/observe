// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `session_health` dashboard widget.
///
/// Displays crash-free session rates, session-count adoption shares, and per-release status totals
/// (`ok`, `errored`, `crashed`, `abnormal`) with non-color cues and Dynamic Type support. Never
/// fabricates unique-user metrics or an invented navigation destination.
@MainActor
public struct DashboardSessionHealthWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let presentation: DashboardSessionHealthPresentation

    @State private var expandedReleases: Set<String> = []

    public init(presentation: DashboardSessionHealthPresentation) {
        self.presentation = presentation
    }

    public var body: some View {
        if presentation.hasOnlyInvalidRollups {
            DashboardWidgetFailureView(
                title: "Invalid session data",
                message: presentation.footerCaption ?? "Session rollups contained invalid values.",
                severity: .warning
            )
        } else if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "heart.text.square",
                title: "No session rollups",
                subtitle: "No session health data matched this query in the selected time range."
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                overallSummaryBar

                VStack(alignment: .leading, spacing: 0) {
                    ForEach(presentation.releases) { row in
                        releaseRowView(row)
                    }
                }
                .background(ObserveColors.surfaceRecessed)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

                if let footerCaption = presentation.footerCaption {
                    Text(footerCaption)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .onChange(of: presentation.releases.map(\.id)) { _, ids in
                expandedReleases = expandedReleases.intersection(Set(ids))
            }
        }
    }

    private var overallSummaryBar: some View {
        let totalText = DashboardTelemetryFormatting.formatCount(presentation.totalSessions)
        let crashedText = DashboardTelemetryFormatting.formatCount(presentation.crashedSessions)

        let overallAccessibilityLabel =
            "Overall crash-free sessions \(presentation.formattedOverallCrashFreeRate), "
            + "\(presentation.overallStatusLabel), \(presentation.totalSessions) sessions, "
            + "\(presentation.crashedSessions) crashed"

        return Group {
            if dynamicTypeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    overallCrashFreeMetric
                    overallStatusBadge
                    Text("\(totalText) sessions · \(crashedText) crashed")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            } else {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                    overallCrashFreeMetric

                    Spacer(minLength: ObserveSpacing.xs)

                    VStack(alignment: .trailing, spacing: ObserveSpacing.xxs) {
                        overallStatusBadge
                        Text("\(totalText) sessions · \(crashedText) crashed")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .monospacedDigit()
                    }
                }
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(overallAccessibilityLabel)
    }

    private var overallCrashFreeMetric: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(presentation.formattedOverallCrashFreeRate)
                .font(ObserveTypography.metricHero)
                .foregroundStyle(severityColor(presentation.overallSeverity))
                .monospacedDigit()

            Text("Crash-free sessions")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    private var overallStatusBadge: some View {
        statusPill(
            label: presentation.overallStatusLabel,
            symbolName: presentation.overallSymbolName,
            severity: presentation.overallSeverity
        )
    }
}

extension DashboardSessionHealthWidgetView {
    private func releaseRowView(_ row: DashboardSessionHealthReleaseRow) -> some View {
        let isExpanded = expandedReleases.contains(row.id)
        let isLongRelease = row.release.count > 28

        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            releaseHeader(row: row, isExpanded: isExpanded, isLongRelease: isLongRelease)

            adoptionBar(row: row)

            statusCountsStrip(row: row)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.sm)
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder
    private func releaseHeader(
        row: DashboardSessionHealthReleaseRow,
        isExpanded: Bool,
        isLongRelease: Bool
    ) -> some View {
        if isLongRelease && !dynamicTypeSize.isAccessibilitySize {
            Button {
                if isExpanded {
                    expandedReleases.remove(row.id)
                } else {
                    expandedReleases.insert(row.id)
                }
            } label: {
                releaseHeaderLabel(row: row, isExpanded: isExpanded)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(row.accessibilityLabel)
            .accessibilityHint(isExpanded ? "Collapses release identifier" : "Expands full release identifier")
        } else {
            releaseHeaderLabel(row: row, isExpanded: isExpanded)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(row.accessibilityLabel)
        }
    }

    @ViewBuilder
    private func releaseHeaderLabel(
        row: DashboardSessionHealthReleaseRow,
        isExpanded: Bool
    ) -> some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                releaseTitleBlock(row: row, lineLimit: nil)
                HStack(spacing: ObserveSpacing.sm) {
                    Text(row.formattedCrashFreeRate)
                        .font(ObserveTypography.statValue)
                        .foregroundStyle(severityColor(row.healthSeverity))
                        .monospacedDigit()
                    statusPill(
                        label: row.healthStatusLabel,
                        symbolName: row.healthSymbolName,
                        severity: row.healthSeverity
                    )
                }
            }
        } else {
            HStack(alignment: .top, spacing: ObserveSpacing.sm) {
                releaseTitleBlock(row: row, lineLimit: isExpanded ? nil : 1)
                    .frame(maxWidth: .infinity, alignment: .leading)

                VStack(alignment: .trailing, spacing: ObserveSpacing.xxs) {
                    Text(row.formattedCrashFreeRate)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(severityColor(row.healthSeverity))
                        .monospacedDigit()

                    statusPill(
                        label: row.healthStatusLabel,
                        symbolName: row.healthSymbolName,
                        severity: row.healthSeverity
                    )
                }
            }
        }
    }

    private func releaseTitleBlock(
        row: DashboardSessionHealthReleaseRow,
        lineLimit: Int?
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(row.release)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(lineLimit)
                .fixedSize(horizontal: false, vertical: true)

            if !row.environments.isEmpty {
                Text(row.environments.joined(separator: ", "))
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
        }
    }

    private func adoptionBar(row: DashboardSessionHealthReleaseRow) -> some View {
        let clampedFraction = min(max(row.sessionAdoptionRate ?? 0, 0), 1)
        let sessionsText = DashboardTelemetryFormatting.formatCount(row.totalSessions)
        let sessionWord = row.totalSessions == 1 ? "session" : "sessions"

        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xs) {
                Text("Session adoption \(row.formattedSessionAdoption)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .monospacedDigit()

                Spacer(minLength: ObserveSpacing.xs)

                Text("\(sessionsText) \(sessionWord)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .monospacedDigit()
            }

            GeometryReader { geometry in
                ZStack(alignment: .leading) {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .fill(ObserveColors.surfaceTrack)
                    if row.sessionAdoptionRate != nil && clampedFraction > 0 {
                        RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                            .fill(ObserveColors.accent)
                            .frame(width: max(2, geometry.size.width * clampedFraction))
                    }
                }
            }
            .frame(height: 6)
            .accessibilityHidden(true)
        }
    }

    private func statusCountsStrip(row: DashboardSessionHealthReleaseRow) -> some View {
        ObserveFlowLayout(horizontalSpacing: ObserveSpacing.sm, verticalSpacing: ObserveSpacing.xxs) {
            statusCountItem(label: "ok", count: row.okSessions, color: ObserveColors.textSecondary)
            statusCountItem(
                label: "errored",
                count: row.erroredSessions,
                color: row.erroredSessions > 0 ? ObserveColors.severityWarning : ObserveColors.textTertiary
            )
            statusCountItem(
                label: "crashed",
                count: row.crashedSessions,
                color: row.crashedSessions > 0 ? ObserveColors.severityCritical : ObserveColors.textTertiary
            )
            statusCountItem(
                label: "abnormal",
                count: row.abnormalSessions,
                color: row.abnormalSessions > 0 ? ObserveColors.severityWarning : ObserveColors.textTertiary
            )
        }
    }

    private func statusCountItem(label: String, count: Int64, color: Color) -> some View {
        Text("\(DashboardTelemetryFormatting.formatCount(count)) \(label)")
            .font(ObserveTypography.codeCompact)
            .foregroundStyle(color)
            .monospacedDigit()
    }

    private func statusPill(
        label: String,
        symbolName: String,
        severity: ObserveSeverity
    ) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: symbolName)
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text(label)
                .font(ObserveTypography.microLabel)
        }
        .foregroundStyle(severity == .neutral ? ObserveColors.textSecondary : severity.color)
        .padding(.horizontal, ObserveSpacing.xs + 2)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(severity == .neutral ? ObserveColors.surfaceControl : severity.surfaceColor)
        .overlay(
            Capsule()
                .stroke(
                    severity == .neutral ? ObserveColors.borderDefault : severity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
    }

    private func severityColor(_ severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.textPrimary : severity.color
    }
}
