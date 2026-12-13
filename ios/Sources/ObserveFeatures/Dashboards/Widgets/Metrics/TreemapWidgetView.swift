// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Concrete SwiftUI view for a `treemap` dashboard widget.
@MainActor
public struct TreemapWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<TreemapWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<TreemapWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "square.grid.2x2") { model in
            ObserveTreemapChart(
                roots: model.roots,
                dimensions: model.dimensions,
                labelMode: model.labelMode,
                colourMode: model.colourMode,
                total: model.total,
                formattedTotal: model.formattedTotal,
                unit: model.unit,
                accessibilityTitle: title
            )
        }
    }
}
