// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for ordered conversion `funnel` dashboard widgets.
@MainActor
public struct FunnelWidgetView: View {
    public let title: String
    public let widthMode: DashboardLayoutWidthMode
    public let outcome: MetricWidgetOutcome<FunnelWidgetPresentation>

    public init(
        title: String,
        widthMode: DashboardLayoutWidthMode = .regular,
        outcome: MetricWidgetOutcome<FunnelWidgetPresentation>
    ) {
        self.title = title
        self.widthMode = widthMode
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.bar.doc.horizontal") { model in
            ObserveFunnelChart(
                stages: model.stages,
                layout: model.layout,
                preferCompactLayout: widthMode == .compact,
                endToEndConversionText: model.endToEndConversionText,
                anomalyBanner: model.anomalyBanner,
                accessibilityTitle: title
            )
        }
    }
}
