// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for `meter` dashboard widgets.
@MainActor
public struct MeterWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<MeterWidgetPresentation>

    public init(title: String, outcome: MetricWidgetOutcome<MeterWidgetPresentation>) {
        self.title = title
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "gauge.with.needle") { model in
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ObserveLinearMeter(
                    presentation: model.meter,
                    accessibilityTitle: title
                )

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }
}
