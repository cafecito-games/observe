// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for grouped distribution `box_plot` dashboard widgets.
@MainActor
public struct BoxPlotWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let isCompactWidth: Bool
    public let outcome: MetricWidgetOutcome<BoxPlotWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        isCompactWidth: Bool = false,
        outcome: MetricWidgetOutcome<BoxPlotWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.isCompactWidth = isCompactWidth
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "slider.horizontal.below.rectangle") { model in
            ObserveBoxPlotChart(
                model: model.chartModel,
                showAxes: true,
                rowHeight: rowHeight,
                isCompactWidth: isCompactWidth,
                accessibilityTitle: title
            )
        }
    }
}
