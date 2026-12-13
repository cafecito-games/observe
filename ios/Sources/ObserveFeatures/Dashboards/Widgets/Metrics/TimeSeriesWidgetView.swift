// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for `timeseries` dashboard widgets.
@MainActor
public struct TimeSeriesWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<TimeSeriesWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<TimeSeriesWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.xyaxis.line") { model in
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                if let warning = model.baselineWarning {
                    baselineWarningStrip(warning)
                }

                ObserveSegmentedTimeSeriesChart(
                    series: model.series,
                    baselineSeries: model.baselineSeries,
                    comparisonLabel: model.comparisonLabel,
                    baselineWarning: model.baselineWarning,
                    bucketStep: model.bucketStep,
                    unit: model.unit,
                    timeRange: model.timeDomain,
                    threshold: model.threshold,
                    showAxes: true,
                    legendStyle: (model.series.count > 1 || !model.baselineSeries.isEmpty) ? .compact : .hidden,
                    accessibilityTitle: title,
                    height: effectiveChartHeight(hasWarning: model.baselineWarning != nil)
                )
            }
        }
    }

    private func baselineWarningStrip(_ warning: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveSeverity.warning.color)
            Text(warning)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(Color.observeTextSecondary)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .accessibilityElement(children: .combine)
    }

    private func effectiveChartHeight(hasWarning: Bool) -> CGFloat {
        let baseHeight: CGFloat
        switch rowHeight {
        case .compact:
            baseHeight = 96
        case .medium:
            baseHeight = 148
        case .tall:
            baseHeight = 220
        }
        guard hasWarning else {
            return baseHeight
        }
        return max(baseHeight - 20, 72)
    }
}
