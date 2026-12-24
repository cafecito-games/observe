// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Tappable alert card for a currently firing rule with value, threshold multiple, duration,
/// severity accent bar, and `ObserveChart` sparkline.
@MainActor
internal struct NowFiringRuleCard: View {
    let item: NowAlertRuleItem
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: 0) {
                Rectangle()
                    .fill(item.observeSeverity.color)
                    .frame(width: 3)

                VStack(alignment: .leading, spacing: 0) {
                    headerRow

                    Text(item.conditionSummary)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(2)
                        .padding(.top, ObserveSpacing.xxs)

                    if let formattedValue = item.formattedValue {
                        valueRow(formattedValue: formattedValue)
                            .padding(.top, ObserveSpacing.sm)
                    }

                    sparklineView
                }
                .padding(.vertical, ObserveSpacing.md)
                .padding(.horizontal, ObserveSpacing.md + ObserveSpacing.xxs)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(ObserveColors.surfaceCard)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(item.observeSeverity.borderColor, lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
        .accessibilityHint("Opens alert detail for \(item.alertWindow.shortLabel)")
    }

    private var headerRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
            Text(item.displayTitle)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            Spacer(minLength: ObserveSpacing.xs)

            Text("FIRING \(item.durationLabel)")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(item.observeSeverity.color)
                .lineLimit(1)
        }
    }

    private func valueRow(formattedValue: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
            Text(formattedValue)
                .font(ObserveTypography.metricHero)
                .foregroundStyle(ObserveColors.textPrimary)

            if let thresholdMultipleLabel = item.thresholdMultipleLabel {
                Text(thresholdMultipleLabel)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
        }
    }

    @ViewBuilder
    private var sparklineView: some View {
        switch item.sparklineState {
        case .loaded(let sparklineData) where !sparklineData.points.isEmpty:
            ObserveChart.sparkline(
                points: sparklineData.points,
                color: item.observeSeverity.color,
                threshold: item.chartThreshold,
                showAreaFill: true,
                unit: sparklineData.unit,
                timeRange: sparklineData.timeRange,
                accessibilityTitle: "\(item.displayTitle) over \(item.alertWindow.shortLabel)",
                height: 40
            )
            .padding(.top, ObserveSpacing.sm)
        case .loading:
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .fill(ObserveColors.surfaceRecessed)
                .frame(height: 40)
                .padding(.top, ObserveSpacing.sm)
                .accessibilityHidden(true)
        case .idle,
            .loaded,
            .failed,
            .none:
            EmptyView()
        }
    }

    private var accessibilitySummary: String {
        var components: [String] = [
            item.displayTitle,
            "\(item.severity.rawValue) firing for \(item.durationLabel)",
        ]
        if let formattedValue = item.formattedValue {
            components.append("current value \(formattedValue)")
        }
        if let thresholdMultipleLabel = item.thresholdMultipleLabel {
            components.append(thresholdMultipleLabel)
        }
        components.append(item.conditionSummary)
        return components.joined(separator: ", ")
    }
}

/// Tappable alert card for a rule currently in `.pending` evaluation state.
@MainActor
internal struct NowPendingRuleCard: View {
    let item: NowAlertRuleItem
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: 0) {
                Rectangle()
                    .fill(ObserveColors.severityWarning)
                    .frame(width: 3)

                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    headerRow
                    pendingSparklineView
                }
                .padding(.vertical, ObserveSpacing.md)
                .padding(.horizontal, ObserveSpacing.md + ObserveSpacing.xxs)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(ObserveColors.surfaceCard)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilitySummary)
        .accessibilityHint("Opens alert detail for \(item.alertWindow.shortLabel)")
    }

    private var headerRow: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(item.displayTitle)
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.tail)

                Text("\(item.conditionSummary) · \(item.durationLabel)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(2)
            }

            Spacer(minLength: ObserveSpacing.sm)

            VStack(alignment: .trailing, spacing: ObserveSpacing.xxs) {
                if let formattedValue = item.formattedValue {
                    Text(formattedValue)
                        .font(ObserveTypography.statValue)
                        .foregroundStyle(ObserveColors.textPrimary)
                }

                Text("PENDING")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.severityWarning)
            }
        }
    }

    @ViewBuilder
    private var pendingSparklineView: some View {
        if case .loaded(let sparklineData) = item.sparklineState, !sparklineData.points.isEmpty {
            ObserveChart.sparkline(
                points: sparklineData.points,
                color: ObserveColors.severityWarning,
                threshold: item.chartThreshold,
                showAreaFill: true,
                unit: sparklineData.unit,
                timeRange: sparklineData.timeRange,
                accessibilityTitle: "\(item.displayTitle) over \(item.alertWindow.shortLabel)",
                height: 28
            )
        }
    }

    private var accessibilitySummary: String {
        var components: [String] = [
            item.displayTitle,
            "pending for \(item.durationLabel)",
        ]
        if let formattedValue = item.formattedValue {
            components.append("current value \(formattedValue)")
        }
        components.append(item.conditionSummary)
        return components.joined(separator: ", ")
    }
}

/// Compact row for an alert rule that recovered from `.firing` to `.ok` today.
@MainActor
internal struct NowResolvedTodayRow: View {
    let item: NowResolvedItem
    let onSelect: () -> Void

    var body: some View {
        Button(action: onSelect) {
            HStack(spacing: ObserveSpacing.sm + ObserveSpacing.xxs) {
                Circle()
                    .fill(ObserveColors.severityHealthy)
                    .frame(width: 7, height: 7)
                    .accessibilityHidden(true)

                Text(item.summaryTitle)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)

                Spacer(minLength: ObserveSpacing.sm)

                Text(item.relativeTimeLabel)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
            .padding(.vertical, ObserveSpacing.sm)
            .padding(.horizontal, ObserveSpacing.xs)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Resolved \(item.summaryTitle), \(item.relativeTimeLabel)")
        .accessibilityHint("Opens alert detail")
    }
}
