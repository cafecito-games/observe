// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for daily activity `calendar_heatmap` dashboard widgets.
@MainActor
public struct CalendarHeatmapWidgetView: View {
    public let title: String
    public let widthMode: DashboardLayoutWidthMode
    public let outcome: MetricWidgetOutcome<CalendarHeatmapWidgetPresentation>

    public init(
        title: String,
        widthMode: DashboardLayoutWidthMode = .regular,
        outcome: MetricWidgetOutcome<CalendarHeatmapWidgetPresentation>
    ) {
        self.title = title
        self.widthMode = widthMode
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "calendar") { model in
            ObserveCalendarHeatmapChart(
                model: model.calendarModel,
                accessibilityTitle: title,
                compactLayout: widthMode == .compact
            )
        }
    }
}
