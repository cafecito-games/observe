// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for group-mode and time-sliced distribution `heatmap` dashboard widgets.
@MainActor
public struct HeatmapWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let widthMode: DashboardLayoutWidthMode
    public let outcome: MetricWidgetOutcome<HeatmapWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        widthMode: DashboardLayoutWidthMode = .regular,
        outcome: MetricWidgetOutcome<HeatmapWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.widthMode = widthMode
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "square.grid.3x3.fill") { model in
            switch model.content {
            case .group(let heatmap, _):
                ObserveHeatmapChart(
                    model: heatmap,
                    accessibilityTitle: title
                )
            case .distribution(let distributionModel):
                ObserveDistributionHeatmapChart(
                    model: distributionModel,
                    isCompact: widthMode == .compact,
                    chartHeight: distributionChartHeight,
                    accessibilityTitle: title
                )
            }
        }
    }

    private var distributionChartHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 108
        case .medium:
            return 164
        case .tall:
            return 232
        }
    }
}
