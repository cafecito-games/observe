// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeCalendarHeatmapRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
                return makeCalendarHeatmapChrome(outcome: outcome)
            },
            makeBody: { context in
                let outcome = CalendarHeatmapWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
                let effectiveWidthMode: DashboardLayoutWidthMode =
                    (context.widthMode == .compact || context.columnSpan <= 4) ? .compact : .regular
                return CalendarHeatmapWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    widthMode: effectiveWidthMode,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeCalendarHeatmapChrome(
        outcome: MetricWidgetOutcome<CalendarHeatmapWidgetPresentation>
    ) -> DashboardWidgetCardChrome {
        switch outcome {
        case .loaded(let model):
            return DashboardWidgetCardChrome(
                subtitle: model.subtitle,
                severity: .neutral,
                headerStatus: nil,
                accessibilityValue: model.accessibilitySummary,
                accessibilityHint: nil,
                onTap: nil
            )
        case .empty(let title, let subtitle):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .neutral,
                headerStatus: nil,
                accessibilityValue: "\(title). \(subtitle)",
                accessibilityHint: nil,
                onTap: nil
            )
        case .dataError(let title, let message):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .warning,
                headerStatus: DashboardWidgetHeaderStatus(
                    label: "Warning",
                    systemImage: "exclamationmark.triangle.fill",
                    severity: .warning
                ),
                accessibilityValue: "\(title). \(message)",
                accessibilityHint: nil,
                onTap: nil
            )
        case .serverSupportRequired(let copy):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .neutral,
                headerStatus: nil,
                accessibilityValue: "\(copy.title). \(copy.message)",
                accessibilityHint: nil,
                onTap: nil
            )
        }
    }
}
