// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    /// Registers concrete renderers for all eighteen metric dashboard widget types.
    public static func metricWidgets() -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()
        registry.register(.stat, registration: makeStatRegistration())
        registry.register(.meter, registration: makeMeterRegistration())
        registry.register(.timeseries, registration: makeTimeSeriesRegistration())
        registry.register(.quantileBand, registration: makeQuantileBandRegistration())
        registry.register(.stackedArea, registration: makeStackedAreaRegistration())
        registry.register(.bar, registration: makeBarRegistration())
        registry.register(.pie, registration: makePieRegistration())
        registry.register(.heatmap, registration: makeHeatmapRegistration())
        registry.register(.calendarHeatmap, registration: makeCalendarHeatmapRegistration())
        registry.register(.statusGrid, registration: makeStatusGridRegistration())
        registry.register(.histogram, registration: makeHistogramRegistration())
        registry.register(.boxPlot, registration: makeBoxPlotRegistration())
        registry.register(.funnel, registration: makeFunnelRegistration())
        registry.register(.geoMap, registration: makeGeoMapRegistration())
        registry.register(.stateTimeline, registration: makeStateTimelineRegistration())
        registry.register(.treemap, registration: makeTreemapRegistration())
        registry.register(.scatter, registration: makeScatterRegistration())
        registry.register(.table, registration: makeTableRegistration())
        return registry
    }

    internal struct LoadedChromeProjection<Model> {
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
                    rowHeight: context.rowHeight,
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
                    rowHeight: context.rowHeight,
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
                    annotationResults: context.annotationResults,
                    isCompactLayout: context.rowHeight == .compact || context.widthMode == .compact,
                    resolvedWindow: context.resolvedWindow,
                    baselineError: context.baselineError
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
                    widthMode: context.widthMode,
                    presentationMode: context.presentationMode,
                    outcome: outcome,
                    onOpenScopedLogs: context.navigation.openScopedLogs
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
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makePieRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                PieWidgetPresentationBuilder.build(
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
                PieWidgetView(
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
                    rowHeight: context.rowHeight,
                    widthMode: context.widthMode,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeStateTimelineRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                StateTimelineWidgetPresentationBuilder.build(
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
                StateTimelineWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeHistogramRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                HistogramWidgetPresentationBuilder.build(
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
                HistogramWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    outcome: outcome
                )
            }
        )
    }

    private static func makeBoxPlotRegistration() -> DashboardWidgetRegistration {
        makeMetricRegistration(
            build: { context in
                BoxPlotWidgetPresentationBuilder.build(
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
                BoxPlotWidgetView(
                    title: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                    rowHeight: context.rowHeight,
                    isCompactWidth: context.widthMode == .compact,
                    outcome: outcome
                )
            }
        )
    }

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
