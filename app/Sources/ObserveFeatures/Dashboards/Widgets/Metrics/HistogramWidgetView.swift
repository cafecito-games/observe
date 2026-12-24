// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for adaptive distribution `histogram` dashboard widgets.
@MainActor
public struct HistogramWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<HistogramWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<HistogramWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.bar.xaxis") { model in
            ObserveDistributionHistogramChart(
                model: model.chartModel,
                showAxes: true,
                showSummaryStats: rowHeight != .compact,
                accessibilityTitle: title,
                height: chartHeight
            )
        }
    }

    private var chartHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 92
        case .medium:
            return 136
        case .tall:
            return 204
        }
    }
}
