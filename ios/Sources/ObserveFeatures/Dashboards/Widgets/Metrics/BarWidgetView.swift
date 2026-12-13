// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for ranked, grouped, stacked, and 100% stacked `bar` dashboard widgets.
@MainActor
public struct BarWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<BarWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<BarWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.bar.xaxis") { model in
            if model.mode == .ranked && model.orientation == .horizontal {
                ObserveHorizontalBarChart(
                    items: model.items,
                    unit: model.unit,
                    accessibilityTitle: title
                )
            } else {
                ObserveCategoricalBarChart(
                    categories: model.categories,
                    series: model.series,
                    orientation: model.orientation,
                    mode: model.mode,
                    unit: model.unit,
                    categoryAxisTitle: model.categoryKey ?? "Category",
                    accessibilityTitle: title,
                    height: chartHeight,
                    isCompactHeight: rowHeight == .compact
                )
            }
        }
    }

    private var chartHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 108
        case .medium:
            return 156
        case .tall:
            return 228
        }
    }
}
