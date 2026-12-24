// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func makeMetricRegistration<Model: Sendable & Equatable, Content: View>(
        build: @escaping @MainActor (DashboardWidgetRenderContext) -> MetricWidgetOutcome<Model>,
        projection: LoadedChromeProjection<Model>,
        @ViewBuilder makeView:
            @escaping @MainActor (DashboardWidgetRenderContext, MetricWidgetOutcome<Model>) -> Content
    ) -> DashboardWidgetRegistration {
        DashboardWidgetRegistration(
            chrome: { context in
                let config = MetricWidgetResolvedConfig.resolve(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    resolvedWindow: context.resolvedWindow
                )
                return makeChrome(
                    outcome: build(context),
                    context: context,
                    metricName: config.metricName,
                    projection: projection
                )
            },
            makeBody: { context in
                makeView(context, build(context))
            }
        )
    }

    private static func makeChrome<Model: Sendable & Equatable>(
        outcome: MetricWidgetOutcome<Model>,
        context: DashboardWidgetRenderContext,
        metricName: String?,
        projection: LoadedChromeProjection<Model>
    ) -> DashboardWidgetCardChrome {
        let descriptor: MetricWidgetChromeDescriptor
        switch outcome {
        case .loaded(let model):
            descriptor = MetricWidgetChromeDescriptor(
                subtitle: projection.subtitle(model),
                severity: projection.severity(model),
                accessibilityValue: projection.accessibility(model),
                metricName: metricName,
                isPlaceholder: false
            )
        case .empty(let title, let subtitle):
            descriptor = MetricWidgetChromeDescriptor(
                subtitle: nil,
                severity: .neutral,
                accessibilityValue: "\(title). \(subtitle)",
                metricName: metricName,
                isPlaceholder: false
            )
        case .dataError(let title, let message):
            descriptor = MetricWidgetChromeDescriptor(
                subtitle: nil,
                severity: .warning,
                accessibilityValue: "\(title). \(message)",
                metricName: nil,
                isPlaceholder: true
            )
        case .serverSupportRequired(let copy):
            descriptor = MetricWidgetChromeDescriptor(
                subtitle: nil,
                severity: .neutral,
                accessibilityValue: "\(copy.title). \(copy.message)",
                metricName: nil,
                isPlaceholder: true
            )
        }
        return MetricWidgetChromeFactory.make(context: context, descriptor: descriptor)
    }
}
