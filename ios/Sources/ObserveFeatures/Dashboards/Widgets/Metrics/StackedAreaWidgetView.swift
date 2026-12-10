// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for `stacked_area` dashboard widgets.
@MainActor
public struct StackedAreaWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<StackedAreaWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<StackedAreaWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.line.uptrend.xyaxis") { model in
            ObserveStackedAreaChart(
                series: model.series,
                unit: model.unit,
                timeRange: model.timeDomain,
                threshold: model.threshold,
                showAxes: true,
                legendStyle: model.series.count > 1 ? .compact : .hidden,
                accessibilityTitle: title,
                height: chartHeight
            )
        }
    }

    private var chartHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 96
        case .medium:
            return 148
        case .tall:
            return 220
        }
    }
}
