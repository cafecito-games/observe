// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for discrete `state_timeline` dashboard widgets.
@MainActor
public struct StateTimelineWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<StateTimelineWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<StateTimelineWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.bar.xaxis") { model in
            ObserveStateTimelineChart(
                model: model.timeline,
                isCompact: rowHeight == .compact,
                accessibilityTitle: title
            )
        }
    }
}
