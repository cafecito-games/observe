// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for `stat` dashboard widgets.
@MainActor
public struct StatWidgetView: View {
    @Environment(\.dashboardPresentationMode) private var presentationMode

    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<StatWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<StatWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "number") { model in
            VStack(alignment: .leading, spacing: verticalSpacing) {
                Text(model.formattedValue)
                    .font(presentationMode == .glance ? DashboardGlanceTokens.metricHero : ObserveTypography.metricHero)
                    .foregroundStyle(valueColor(for: model.severity))
                    .lineLimit(1)
                    .minimumScaleFactor(rowHeight == .compact ? 0.65 : 0.7)

                if let targetProgress = model.targetProgress {
                    targetProgressView(targetProgress, severity: model.severity)
                }

                if let comparison = model.comparison {
                    comparisonView(comparison)
                }

                if model.hasSparkline {
                    let sparkSeries = ObserveSegmentedChartSeries(
                        id: "stat-sparkline",
                        name: title,
                        segments: model.sparklineSegments,
                        color: sparklineColor(for: model.severity),
                        strokePattern: .solid,
                        summaryValue: model.value
                    )
                    ObserveSegmentedTimeSeriesChart(
                        series: [sparkSeries],
                        unit: model.unit,
                        timeRange: model.sparklineTimeDomain,
                        showAxes: false,
                        legendStyle: .hidden,
                        accessibilityTitle: "\(title) trend",
                        height: sparklineHeight(hasTargetProgress: model.targetProgress != nil)
                    )
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private var verticalSpacing: CGFloat {
        (rowHeight == .compact && presentationMode != .glance) ? ObserveSpacing.xs : ObserveSpacing.sm
    }

    private func sparklineHeight(hasTargetProgress: Bool) -> CGFloat {
        if presentationMode == .glance {
            return hasTargetProgress ? 42 : 52
        }
        if rowHeight == .compact {
            return hasTargetProgress ? 20 : 28
        }
        return hasTargetProgress ? 30 : 38
    }

    private func targetProgressView(
        _ targetProgress: StatTargetProgressPresentation,
        severity: ObserveSeverity
    ) -> some View {
        let trackHeight: CGFloat = presentationMode == .glance ? 8 : (rowHeight == .compact ? 4 : 6)
        let fillColor = severity == .neutral ? ObserveColors.accent : severity.color

        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            GeometryReader { geometry in
                let width = max(geometry.size.width, 0)
                let fillWidth = width * CGFloat(targetProgress.fillFraction)

                ZStack(alignment: .leading) {
                    Capsule()
                        .fill(ObserveColors.surfaceTrack)

                    if fillWidth > 0 {
                        Capsule()
                            .fill(fillColor)
                            .frame(width: fillWidth)
                    }
                }
            }
            .frame(height: trackHeight)
            .accessibilityHidden(true)

            HStack(spacing: ObserveSpacing.xs) {
                Text(targetProgress.displayLabel)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)

                Spacer(minLength: ObserveSpacing.xxs)

                if targetProgress.isAboveTarget {
                    targetStatusBadge(text: "Above target", systemImage: "arrow.up.right", color: fillColor)
                } else if targetProgress.isAtTarget {
                    targetStatusBadge(text: "Target met", systemImage: "checkmark.circle.fill", color: fillColor)
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(targetProgress.accessibilityDescription)
    }

    private func targetStatusBadge(text: String, systemImage: String, color: Color) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: systemImage)
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text(text)
                .font(ObserveTypography.microLabel)
                .lineLimit(1)
        }
        .foregroundStyle(color)
    }

    @ViewBuilder
    private func comparisonView(_ comparison: StatComparisonPresentation) -> some View {
        switch comparison {
        case .delta(let delta):
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: delta.direction.systemImage)
                    .font(ObserveTypography.microLabel)
                    .accessibilityHidden(true)

                Text(delta.displayText)
                    .font(ObserveTypography.codeCompact)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)

                Text(delta.periodLabel)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
            .foregroundStyle(favorabilityColor(for: delta.favorability))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(delta.accessibilityDescription)

        case .unavailable(let label):
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)
        }
    }

    private func valueColor(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.textPrimary
        }
    }

    private func favorabilityColor(for favorability: StatDeltaFavorability) -> Color {
        switch favorability {
        case .favorable:
            return ObserveColors.severityHealthy
        case .unfavorable:
            return ObserveColors.severityCritical
        case .neutral:
            return ObserveColors.textSecondary
        }
    }

    private func sparklineColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.accent : severity.color
    }
}
