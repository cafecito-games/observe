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
    public let outcome: MetricWidgetOutcome<StatWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<StatWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "number") { model in
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                Text(model.formattedValue)
                    .font(presentationMode == .glance ? DashboardGlanceTokens.metricHero : ObserveTypography.metricHero)
                    .foregroundStyle(valueColor(for: model.severity))
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)

                if let comparison = model.comparison {
                    comparisonView(comparison, severity: model.severity)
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
                        height: presentationMode == .glance ? 52 : 38
                    )
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    @ViewBuilder
    private func comparisonView(
        _ comparison: StatComparisonPresentation,
        severity: ObserveSeverity
    ) -> some View {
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

                Text("vs prior")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
            .foregroundStyle(deltaColor(for: severity))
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

    private func deltaColor(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy:
            return ObserveColors.severityHealthy
        case .neutral:
            return ObserveColors.textSecondary
        }
    }

    private func sparklineColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.accent : severity.color
    }
}
