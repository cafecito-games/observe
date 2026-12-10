// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// One-row-per-trace summary card rendered in the **Traces** list.
///
/// Displays the representative transaction name, whole-trace duration, participating services,
/// abbreviated trace identifier, error/span/transaction/service counts, and relative activity
/// timestamp while adapting cleanly to accessibility Dynamic Type sizes and increased contrast.
@MainActor
internal struct TraceSummaryRowView: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    let summary: TraceSummary
    let relativeTimestamp: String
    let onTap: () -> Void

    internal var body: some View {
        Button(action: onTap) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                headerSection
                metadataSection
                footerSection
            }
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget, alignment: .leading)
            .background(summary.hasError ? ObserveSeverity.critical.surfaceColor : ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(borderColor, lineWidth: ObserveFilterMetrics.borderWidth(for: colorSchemeContrast))
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(
            TraceListPresentation.summaryRowAccessibilityLabel(
                for: summary,
                relativeTimestamp: relativeTimestamp
            )
        )
        .accessibilityHint("Opens distributed trace waterfall")
        .accessibilityIdentifier("trace-summary-row-\(summary.traceID)")
    }

    private var borderColor: Color {
        if summary.hasError {
            return colorSchemeContrast == .increased
                ? ObserveSeverity.critical.color
                : ObserveSeverity.critical.borderColor
        }
        return colorSchemeContrast == .increased ? ObserveColors.borderStrong : ObserveColors.borderDefault
    }

    private var durationText: String {
        TraceListPresentation.formatDuration(milliseconds: summary.durationMilliseconds)
    }

    @ViewBuilder
    private var headerSection: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                titleLabel
                durationLabel
            }
        } else {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                titleLabel
                Spacer(minLength: ObserveSpacing.sm)
                durationLabel
            }
        }
    }

    private var titleLabel: some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
            if summary.hasError {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .accessibilityHidden(true)
            }

            Text(summary.name)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(summary.hasError ? ObserveSeverity.critical.color : ObserveColors.textPrimary)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
                .truncationMode(.tail)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var durationLabel: some View {
        Text(durationText)
            .font(ObserveTypography.code.weight(.semibold))
            .monospacedDigit()
            .foregroundStyle(summary.hasError ? ObserveSeverity.critical.color : ObserveColors.textSecondary)
            .fixedSize()
    }

    @ViewBuilder
    private var metadataSection: some View {
        let abbreviatedID = TraceWaterfallBuilder.abbreviatedTraceID(summary.traceID)
        let serviceLabel = TraceListPresentation.serviceDisplayText(for: summary.services)

        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                if let serviceLabel {
                    Text(serviceLabel)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                Text(abbreviatedID)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(secondaryMutedColor)
            }
        } else {
            HStack(spacing: ObserveSpacing.sm) {
                if let serviceLabel {
                    Text(serviceLabel)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                Text(abbreviatedID)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(secondaryMutedColor)
                    .lineLimit(1)
            }
        }
    }

    @ViewBuilder
    private var footerSection: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                outcomeLabel
                HStack(spacing: ObserveSpacing.sm) {
                    Text(TraceListPresentation.spanCountText(summary.spanCount))
                    if summary.transactionCount > 1 {
                        Text(TraceListPresentation.transactionCountText(summary.transactionCount))
                    }
                    if summary.services.count > 1 {
                        Text(TraceListPresentation.serviceCountText(summary.services.count))
                    }
                }
                .font(ObserveTypography.caption)
                .foregroundStyle(secondaryMutedColor)

                Text(relativeTimestamp)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(secondaryMutedColor)
            }
        } else {
            HStack(spacing: ObserveSpacing.sm) {
                outcomeLabel

                Text(TraceListPresentation.spanCountText(summary.spanCount))
                    .font(ObserveTypography.caption)
                    .foregroundStyle(secondaryMutedColor)

                if summary.transactionCount > 1 {
                    Text(TraceListPresentation.transactionCountText(summary.transactionCount))
                        .font(ObserveTypography.caption)
                        .foregroundStyle(secondaryMutedColor)
                }

                if summary.services.count > 1 {
                    Text(TraceListPresentation.serviceCountText(summary.services.count))
                        .font(ObserveTypography.caption)
                        .foregroundStyle(secondaryMutedColor)
                }

                Spacer(minLength: ObserveSpacing.xs)

                Text(relativeTimestamp)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(secondaryMutedColor)
            }
            .lineLimit(1)
        }
    }

    private var outcomeLabel: some View {
        Text(TraceListPresentation.outcomeText(for: summary))
            .font(summary.hasError ? ObserveTypography.captionSemibold : ObserveTypography.caption)
            .foregroundStyle(
                summary.hasError ? ObserveSeverity.critical.color : ObserveSeverity.healthy.color
            )
    }

    private var secondaryMutedColor: Color {
        colorSchemeContrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted
    }
}
