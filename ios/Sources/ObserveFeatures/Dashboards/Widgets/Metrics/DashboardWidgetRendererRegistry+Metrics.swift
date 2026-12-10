// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    /// Registers concrete renderers for all seven metric dashboard widget types (`stat`, `meter`,
    /// `timeseries`, `quantile_band`, `stacked_area`, `bar`, `heatmap`) alongside explicit
    /// server-support placeholder handling for `histogram` and formula-backed widgets.
    public static func metricWidgets() -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()
        registry.register(.stat, registration: makeStatRegistration())
        registry.register(.meter, registration: makeMeterRegistration())
        registry.register(.timeseries, registration: makeTimeSeriesRegistration())
        registry.register(.quantileBand, registration: makeQuantileBandRegistration())
        registry.register(.stackedArea, registration: makeStackedAreaRegistration())
        registry.register(.bar, registration: makeBarRegistration())
        registry.register(.heatmap, registration: makeHeatmapRegistration())
        registry.register(.histogram, registration: makeHistogramPlaceholderRegistration())
        return registry
    }

    private struct LoadedChromeProjection<Model> {
        let subtitle: (Model) -> String
        let severity: (Model) -> ObserveSeverity
        let accessibility: (Model) -> String
    }

    private static func makeStatRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                StatWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
            },
            projection: LoadedChromeProjection(
                subtitle: \.subtitle,
                severity: \.severity,
                accessibility: \.accessibilitySummary
            ),
            makeView: { context, outcome in
                StatWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    outcome: outcome
                )
            }
        )
    }

    private static func makeMeterRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                MeterWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
            },
            projection: LoadedChromeProjection(
                subtitle: \.subtitle,
                severity: \.severity,
                accessibility: \.accessibilitySummary
            ),
            makeView: { context, outcome in
                MeterWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    outcome: outcome
                )
            }
        )
    }

    private static func makeTimeSeriesRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                TimeSeriesWidgetPresentationBuilder.build(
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
                TimeSeriesWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeQuantileBandRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                QuantileBandWidgetPresentationBuilder.build(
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
                QuantileBandWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeStackedAreaRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                StackedAreaWidgetPresentationBuilder.build(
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
                StackedAreaWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeBarRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                BarWidgetPresentationBuilder.build(
                    widget: context.widget,
                    document: context.document,
                    widgetPlan: context.widgetPlan,
                    data: context.data,
                    resolvedWindow: context.resolvedWindow
                )
            },
            projection: LoadedChromeProjection(
                subtitle: \.subtitle,
                severity: \.severity,
                accessibility: \.accessibilitySummary
            ),
            makeView: { context, outcome in
                BarWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    outcome: outcome
                )
            }
        )
    }

    private static func makeHeatmapRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                HeatmapWidgetPresentationBuilder.build(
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
                HeatmapWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    outcome: outcome
                )
            }
        )
    }

    private static func makeHistogramPlaceholderRegistration() -> DashboardWidgetRegistration {
        let fallback = DashboardPlaceholderCopy(
            systemImage: "chart.bar.xaxis",
            badgeText: "SERVER SUPPORT",
            title: "Needs server support",
            message: "Distribution histograms require server bucket distribution support before they can render."
        )
        return DashboardWidgetRegistration(
            chrome: { context in
                let copy = MetricWidgetPlaceholderResolver.placeholderCopy(for: context.widget) ?? fallback
                return MetricWidgetChromeFactory.make(
                    context: context,
                    descriptor: MetricWidgetChromeDescriptor(
                        subtitle: nil,
                        severity: .neutral,
                        accessibilityValue: "\(copy.title). \(copy.message)",
                        metricName: nil,
                        isPlaceholder: true
                    )
                )
            },
            makeBody: { context in
                let copy = MetricWidgetPlaceholderResolver.placeholderCopy(for: context.widget) ?? fallback
                DashboardWidgetPlaceholderView(
                    systemImage: copy.systemImage,
                    badgeText: copy.badgeText,
                    title: copy.title,
                    message: copy.message
                )
            }
        )
    }

    private static func makeMetricRegistration<Model: Sendable & Equatable, Content: View>(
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
