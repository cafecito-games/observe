// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for ranked horizontal `bar` dashboard widgets.
@MainActor
public struct BarWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<BarWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<BarWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.bar.xaxis") { model in
            ObserveHorizontalBarChart(
                items: model.items,
                unit: model.unit,
                accessibilityTitle: title
            )
        }
    }
}
