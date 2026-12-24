// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for proportional `pie` and `donut` dashboard widgets.
@MainActor
public struct PieWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<PieWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<PieWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.pie") { model in
            ObservePieChart(
                slices: model.slices,
                style: model.style,
                labelMode: model.labelMode,
                showTotal: model.showTotal,
                total: model.total,
                formattedTotal: model.formattedTotal,
                unit: model.unit,
                accessibilityTitle: title
            )
        }
    }
}
