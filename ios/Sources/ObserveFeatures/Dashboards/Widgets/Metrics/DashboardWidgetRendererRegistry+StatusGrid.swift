// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeStatusGridRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                let outcome = StatusGridWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
                return makeStatusGridChrome(outcome: outcome)
            },
            makeBody: { context in
                makeStatusGridView(for: context)
            }
        )
    }

    private static func makeStatusGridView(for context: DashboardWidgetRenderContext) -> StatusGridWidgetView {
        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: context.widget,
            document: context.document,
            widgetPlan: context.widgetPlan,
            data: context.data,
            resolvedWindow: context.resolvedWindow
        )
        let onSelectTile: ((ObserveStatusGridTile) -> Void)?
        if context.presentationMode == .viewer, let openMetrics = context.navigation.openMetricsQuery {
            onSelectTile = { tile in
                if let scope = StatusGridTileDrilldown.resolveScope(
                    for: tile,
                    context: context,
                    presentationMode: context.presentationMode
                ) {
                    openMetrics(scope)
                }
            }
        } else {
            onSelectTile = nil
        }
        return StatusGridWidgetView(
            title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
            outcome: outcome,
            onSelectTile: onSelectTile
        )
    }

    private static func makeStatusGridChrome(
        outcome: MetricWidgetOutcome<StatusGridWidgetPresentation>
    ) -> DashboardWidgetCardChrome {
        switch outcome {
        case .loaded(let model):
            return DashboardWidgetCardChrome(
                subtitle: model.subtitle,
                severity: model.severity,
                headerStatus: headerStatus(for: model.severity),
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
                headerStatus: headerStatus(for: .warning),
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

    private static func headerStatus(for severity: ObserveSeverity) -> DashboardWidgetHeaderStatus? {
        switch severity {
        case .critical:
            return DashboardWidgetHeaderStatus(
                label: "Critical",
                systemImage: "exclamationmark.octagon.fill",
                severity: .critical
            )
        case .warning:
            return DashboardWidgetHeaderStatus(
                label: "Warning",
                systemImage: "exclamationmark.triangle.fill",
                severity: .warning
            )
        case .healthy, .neutral:
            return nil
        }
    }
}
