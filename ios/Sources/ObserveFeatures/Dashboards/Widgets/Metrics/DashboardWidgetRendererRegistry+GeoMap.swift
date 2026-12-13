// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeGeoMapRegistration() -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                let outcome = GeoMapWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
                return makeGeoMapChrome(outcome: outcome)
            },
            makeBody: { context in
                makeGeoMapView(for: context)
            }
        )
    }

    private static func makeGeoMapView(for context: DashboardWidgetRenderContext) -> GeoMapWidgetView {
        let outcome = GeoMapWidgetPresentationBuilder.build(
            widget: context.widget,
            document: context.document,
            widgetPlan: context.widgetPlan,
            data: context.data,
            resolvedWindow: context.resolvedWindow
        )
        let prefersSideBySide = context.widthMode != .compact && context.columnSpan >= 8
        let onOpenMetrics: ((ObserveGeoMapMappedRegion) -> Void)?
        if case .loaded(let model) = outcome, context.presentationMode == .viewer {
            let openMetrics = context.navigation.openMetricsQuery
            let regionDimension = model.mapModel.regionDimension
            onOpenMetrics = openMetrics.map { open in
                { region in
                    if let scope = GeoMapRegionDrilldown.resolveScope(
                        for: region,
                        regionDimension: regionDimension,
                        context: context,
                        presentationMode: context.presentationMode
                    ) {
                        open(scope)
                    }
                }
            }
        } else {
            onOpenMetrics = nil
        }

        return GeoMapWidgetView(
            title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
            prefersSideBySide: prefersSideBySide,
            outcome: outcome,
            onOpenMetrics: onOpenMetrics
        )
    }

    private static func makeGeoMapChrome(
        outcome: MetricWidgetOutcome<GeoMapWidgetPresentation>
    ) -> DashboardWidgetCardChrome {
        switch outcome {
        case .loaded(let model):
            return DashboardWidgetCardChrome(
                subtitle: model.subtitle,
                severity: model.severity,
                headerStatus: geoMapHeaderStatus(for: model.severity),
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
                headerStatus: geoMapHeaderStatus(for: .warning),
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

    private static func geoMapHeaderStatus(for severity: ObserveSeverity) -> DashboardWidgetHeaderStatus? {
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
