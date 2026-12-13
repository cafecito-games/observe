// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeTableRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                makeTableChrome(for: context)
            },
            makeBody: { context in
                TableWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow,
                    isCompactWidth: context.widthMode == .compact,
                    externalSortOverride: context.tableSortOverride,
                    onSortOverrideChange: context.onChangeTableSort,
                    onOpenMetricScope: context.navigation.openMetricsQuery
                )
            }
        )
    }

    internal static func makeTableChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        let outcome = TableWidgetPresentationBuilder.build(
            widget: context.widget,
            document: context.document,
            widgetPlan: context.widgetPlan,
            data: context.data,
            resolvedWindow: context.resolvedWindow,
            sortOverride: context.tableSortOverride
        )
        switch outcome {
        case .loaded(let model):
            return DashboardWidgetCardChrome(
                subtitle: model.subtitle,
                severity: model.severity,
                accessibilityValue: model.accessibilitySummary,
                onTap: nil
            )
        case .empty(let title, let subtitle):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .neutral,
                accessibilityValue: "\(title). \(subtitle)",
                onTap: nil
            )
        case .dataError(let title, let message):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .warning,
                accessibilityValue: "\(title). \(message)",
                onTap: nil
            )
        case .serverSupportRequired(let copy):
            return DashboardWidgetCardChrome(
                subtitle: nil,
                severity: .neutral,
                accessibilityValue: "\(copy.title). \(copy.message)",
                onTap: nil
            )
        }
    }
}
