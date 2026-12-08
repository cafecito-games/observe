// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Selected span detail panel docked beneath the waterfall, surfacing timing breakdown, structured
/// `key=value` attributes, quick zoom-to-span focus, and working navigation links to span logs and
/// the correlated issue.
@MainActor
internal struct TraceSpanDetailPanelView: View {
    let row: TraceWaterfallRow
    let onZoomToSpan: () -> Void
    let onOpenLogs: () -> Void
    let onOpenIssue: (() -> Void)?
    let onClose: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            headerRow

            if let subtitle = row.subtitle {
                Text(subtitle)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(2)
                    .textSelection(.enabled)
            }

            timingMetadataRow

            attributesSection

            linksRow
        }
        .padding(ObserveSpacing.md)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(
                    row.isError ? ObserveSeverity.critical.borderColor : ObserveColors.borderDefault,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var headerRow: some View {
        let durationText = TraceWaterfallBuilder.formatRowDuration(milliseconds: row.durationMilliseconds)
        return HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            Text("\(row.displayName) · \(durationText)")
                .font(ObserveTypography.code.weight(.semibold))
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            Spacer(minLength: ObserveSpacing.xs)

            statusBadge

            Button(action: onZoomToSpan) {
                Image(systemName: "scope")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .frame(width: 24, height: 24)
                    .background(ObserveColors.accentSurface)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Zoom waterfall to this span")

            Button(action: onClose) {
                Image(systemName: "xmark")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Close span details")
        }
    }

    private var statusBadge: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            if let iconName = row.visualTreatment.iconSystemName {
                Image(systemName: iconName)
                    .font(ObserveTypography.microLabel)
                    .accessibilityHidden(true)
            }
            Text(row.visualTreatment.statusBadgeLabel)
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
        }
        .foregroundStyle(statusBadgeForeground)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(statusBadgeBackground)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
    }

    private var timingMetadataRow: some View {
        HStack(spacing: ObserveSpacing.md) {
            HStack(spacing: ObserveSpacing.xs) {
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .fill(
                        row.isError
                            ? ObserveSeverity.critical.color
                            : ObserveColors.chartSeries(at: row.servicePaletteIndex)
                    )
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)

                Text(row.serviceName)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Text("Start +\(TraceWaterfallBuilder.formatRowDuration(milliseconds: row.offsetMilliseconds))")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)

            Text("Self \(TraceWaterfallBuilder.formatRowDuration(milliseconds: row.selfDurationMilliseconds))")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)
        }
        .lineLimit(1)
    }

    @ViewBuilder
    private var attributesSection: some View {
        if row.attributes.isEmpty {
            Text("No span attributes recorded")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
        } else {
            ScrollView {
                ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
                    ForEach(row.attributes) { attribute in
                        Text(attribute.chipText)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xs)
                            .background(ObserveColors.surfaceElevated)
                            .overlay(
                                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
                            )
                            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                            .textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 92)
        }
    }

    private var linksRow: some View {
        HStack(spacing: ObserveSpacing.lg) {
            Button(action: onOpenLogs) {
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: "text.alignleft")
                        .font(ObserveTypography.captionSemibold)
                        .accessibilityHidden(true)

                    Text(logsLinkLabel)
                        .font(ObserveTypography.captionSemibold)
                }
                .foregroundStyle(ObserveColors.accentText)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(logsLinkLabel)

            if let issue = row.relatedIssue, let onOpenIssue {
                Button(action: onOpenIssue) {
                    HStack(spacing: ObserveSpacing.xs) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveSeverity.critical.color)
                            .accessibilityHidden(true)

                        Text(issue.isDirectSpanMatch ? "Issue" : "Trace issue")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.accentText)
                    }
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open related issue \(issue.title)")
            }

            Spacer(minLength: 0)
        }
        .padding(.top, ObserveSpacing.xxs)
    }

    private var logsLinkLabel: String {
        if row.correlatedLogCount > 0 {
            return "Logs in this span · \(row.correlatedLogCount)"
        }
        return "Logs in this span"
    }

    private var statusBadgeForeground: Color {
        if row.isError {
            return ObserveSeverity.critical.color
        }
        if row.span.status == .ok {
            return ObserveSeverity.healthy.color
        }
        return ObserveColors.textMuted
    }

    private var statusBadgeBackground: Color {
        if row.isError {
            return ObserveSeverity.critical.surfaceColor
        }
        if row.span.status == .ok {
            return ObserveSeverity.healthy.surfaceColor
        }
        return ObserveColors.surfaceControl
    }
}
