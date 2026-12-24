// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for paired metric `scatter` dashboard widgets.
@MainActor
public struct ScatterWidgetView: View {
    public let title: String
    public let rowHeight: DashboardRowHeight
    public let isCompactWidth: Bool
    public let outcome: MetricWidgetOutcome<ScatterWidgetPresentationModel>

    public init(
        title: String,
        rowHeight: DashboardRowHeight = .medium,
        isCompactWidth: Bool = false,
        outcome: MetricWidgetOutcome<ScatterWidgetPresentationModel>
    ) {
        self.title = title
        self.rowHeight = rowHeight
        self.isCompactWidth = isCompactWidth
        self.outcome = outcome
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "chart.dots.scatter") { model in
            ObserveScatterChart(
                model: model.chartModel,
                showAxes: true,
                rowHeight: rowHeight,
                isCompactWidth: isCompactWidth,
                accessibilityTitle: title
            )
        }
    }
}

extension DashboardWidgetRendererRegistry {
    internal static func makeScatterRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                ScatterWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
            },
            projection: LoadedChromeProjection(
                subtitle: \.subtitle,
                severity: { _ in .neutral },
                accessibility: \.accessibilitySummary
            ),
            makeView: { context, outcome in
                ScatterWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    isCompactWidth: context.widthMode == .compact,
                    outcome: outcome
                )
            }
        )
    }
}
