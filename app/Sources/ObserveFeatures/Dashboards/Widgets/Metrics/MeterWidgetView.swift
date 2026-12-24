// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for `meter` dashboard widgets.
@MainActor
public struct MeterWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let outcome: MetricWidgetOutcome<MeterWidgetPresentation>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        outcome: MetricWidgetOutcome<MeterWidgetPresentation>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "gauge.with.needle") { model in
            switch model.style {
            case .linear:
                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    ObserveLinearMeter(
                        presentation: model.meter,
                        accessibilityTitle: title
                    )

                    Spacer(minLength: 0)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)

            case .radial:
                ObserveRadialMeter(
                    presentation: model.meter,
                    accessibilityTitle: title,
                    isCompactLayout: rowHeight == .compact
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
            }
        }
    }
}
