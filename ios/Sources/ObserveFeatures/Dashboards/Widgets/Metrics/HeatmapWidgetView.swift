// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for grouped series × time `heatmap` dashboard widgets.
@MainActor
public struct HeatmapWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<HeatmapWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<HeatmapWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "square.grid.3x3.fill") { model in
            ObserveHeatmapChart(
                model: model.heatmap,
                accessibilityTitle: title
            )
        }
    }
}
