// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `timeseries` dashboard widget.
public struct TimeSeriesWidgetPresentation: Sendable, Equatable {
    public let series: [ObserveSegmentedChartSeries]
    public let baselineSeries: [ObserveBaselineChartSeries]
    public let comparisonLabel: String?
    public let baselineWarning: String?
    public let bucketStep: TimeInterval?
    public let unit: ObserveChartUnit
    public let timeDomain: ClosedRange<Date>
    public let threshold: ObserveChartThresholdRule?
    public let annotationOverlay: TimeSeriesAnnotationOverlay
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        series: [ObserveSegmentedChartSeries],
        baselineSeries: [ObserveBaselineChartSeries] = [],
        comparisonLabel: String? = nil,
        baselineWarning: String? = nil,
        bucketStep: TimeInterval? = nil,
        unit: ObserveChartUnit,
        timeDomain: ClosedRange<Date>,
        threshold: ObserveChartThresholdRule?,
        annotationOverlay: TimeSeriesAnnotationOverlay = .empty,
        aggregation: MetricAggregation,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.series = series
        self.baselineSeries = baselineSeries
        self.comparisonLabel = comparisonLabel
        self.baselineWarning = baselineWarning
        self.bucketStep = bucketStep
        self.unit = unit
        self.timeDomain = timeDomain
        self.threshold = threshold
        self.annotationOverlay = annotationOverlay
        self.aggregation = aggregation
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for `timeseries` dashboard widgets.
public enum TimeSeriesWidgetPresentationBuilder: Sendable {
    internal struct BuildContext {
        let widget: DashboardWidget
        let widgetPlan: DashboardWidgetPlan?
        let config: MetricWidgetResolvedConfig
        let baselineError: ObserveError?
        let annotationContext: AnnotationBuildContext
        let locale: Locale
    }

    private struct ExtractedSeriesBundle {
        let pairs: [(ordered: MetricOrderedSeries, built: ObserveSegmentedChartSeries)]
        let sawNonFinite: Bool
        let sawOtherValues: Bool

        var series: [ObserveSegmentedChartSeries] {
            pairs.map(\.built)
        }
    }

    private struct SummaryResolution {
        let value: Double?
        let sawNonFinite: Bool
        let sawMissing: Bool
    }

    internal struct LogSeriesInput {
        let index: Int
        let label: String
        let points: [Date: Double]
        let step: TimeInterval
        let config: MetricWidgetResolvedConfig
        let locale: Locale
    }

    internal struct AnnotationBuildContext {
        let results: [DashboardAnnotationRuntimeResult]
        let isCompactLayout: Bool
        let locale: Locale
    }

    internal struct FinalizeInput {
        let widget: DashboardWidget
        let series: [ObserveSegmentedChartSeries]
        let baseline: BaselineResolution
        let bucketStep: TimeInterval?
        let unit: ObserveChartUnit
        let timeDomain: ClosedRange<Date>
        let config: MetricWidgetResolvedConfig
        let annotationContext: AnnotationBuildContext
        let aggregation: MetricAggregation
        let subtitle: String
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        annotationResults: [DashboardAnnotationRuntimeResult] = [],
        isCompactLayout: Bool = false,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        baselineError: ObserveError? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        guard let data else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let annotationContext = AnnotationBuildContext(
            results: annotationResults,
            isCompactLayout: isCompactLayout,
            locale: locale
        )
        let context = BuildContext(
            widget: widget,
            widgetPlan: widgetPlan,
            config: config,
            baselineError: baselineError,
            annotationContext: annotationContext,
            locale: locale
        )
        switch data {
        case .metric(let primary, let previousWindow):
            return buildFromMetric(context: context, primary: primary, previousWindow: previousWindow)
        case .formula(let formulaData):
            return buildFromFormula(context: context, formulaData: formulaData)
        case .log(let primary, let previousWindow, let bucketStep):
            return buildFromLogs(
                context: context,
                primary: primary,
                previousWindow: previousWindow,
                bucketStep: bucketStep
            )
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "Time-series widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        context: BuildContext,
        primary: MetricQueryResult,
        previousWindow: MetricQueryResult?
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractMetricSeries(primary: primary, config: context.config, locale: context.locale)
        guard !extracted.series.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: extracted.sawOtherValues,
                aggregation: context.config.aggregation
            )
        }

        let chartUnit = context.config.chartUnit(from: primary, aggregations: [context.config.aggregation])
        let allDates = extracted.series.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = context.config.timeDomain(from: primary, fallbackDates: allDates)
        let baseline = buildMetricBaseline(
            context: context,
            currentItems: extracted.pairs,
            previousWindow: previousWindow,
            timeDomain: timeDomain
        )
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            top: context.config.top
        )

        return finalizeLoaded(
            FinalizeInput(
                widget: context.widget,
                series: extracted.series,
                baseline: baseline,
                bucketStep: primary.step > 0 ? primary.step : nil,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: context.config,
                annotationContext: context.annotationContext,
                aggregation: context.config.aggregation,
                subtitle: subtitle
            )
        )
    }
}

extension TimeSeriesWidgetPresentationBuilder {
    private static func extractMetricSeries(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig,
        locale: Locale
    ) -> ExtractedSeriesBundle {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
        var builtPairs: [(ordered: MetricOrderedSeries, built: ObserveSegmentedChartSeries)] = []
        var sawNonFinite = false
        var sawOtherValues = false

        for item in ordered {
            let seriesID = canonicalSeriesID(fallback: item.series.name, labels: item.series.labels)
            let seg = MetricWidgetDataExtractor.extractSegments(
                from: item.series,
                aggregation: config.aggregation,
                step: primary.step,
                seriesIDPrefix: seriesID
            )
            sawNonFinite = sawNonFinite || seg.sawNonFinite
            sawOtherValues = sawOtherValues || seg.sawOtherValues

            let summary = resolveSummary(for: item.series, aggregation: config.aggregation)
            sawNonFinite = sawNonFinite || summary.sawNonFinite
            sawOtherValues = sawOtherValues || summary.sawMissing

            guard !seg.segments.isEmpty else {
                continue
            }
            let formatted = summary.value.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
            }
            let built = ObserveSegmentedChartSeries(
                id: seriesID,
                name: item.displayLabel,
                segments: seg.segments,
                color: ObserveColors.chartSeries(at: item.paletteIndex),
                strokePattern: item.strokePattern,
                summaryValue: summary.value,
                formattedSummaryValue: formatted
            )
            builtPairs.append((ordered: item, built: built))
        }

        return ExtractedSeriesBundle(pairs: builtPairs, sawNonFinite: sawNonFinite, sawOtherValues: sawOtherValues)
    }

    private static func resolveSummary(
        for series: MetricSeries,
        aggregation: MetricAggregation
    ) -> SummaryResolution {
        switch MetricWidgetDataExtractor.summaryValue(for: series, aggregation: aggregation) {
        case .value(let val):
            return SummaryResolution(value: val, sawNonFinite: false, sawMissing: false)
        case .nonFinite:
            return SummaryResolution(value: nil, sawNonFinite: true, sawMissing: false)
        case .missingAggregation:
            return SummaryResolution(value: nil, sawNonFinite: false, sawMissing: true)
        case .empty:
            return SummaryResolution(value: nil, sawNonFinite: false, sawMissing: false)
        }
    }

    internal static func failureOrEmpty(
        sawNonFinite: Bool,
        sawOtherValues: Bool,
        aggregation: MetricAggregation
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        if sawNonFinite {
            return .dataError(
                title: "Invalid metric data",
                message: "Metric response contained non-finite values for '\(aggregation.rawValue)'."
            )
        }
        if sawOtherValues {
            return .dataError(
                title: "Missing aggregation",
                message: "Metric response did not include requested aggregation '\(aggregation.rawValue)'."
            )
        }
        return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
    }

    internal static func finalizeLoaded(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let combinedValues =
            input.series.flatMap { $0.allPoints.map(\.value) }
            + input.baseline.series.flatMap { $0.allPoints.map(\.value) }
        let annotationOverlay = TimeSeriesAnnotationBuilder.build(
            from: input.annotationContext.results,
            window: input.timeDomain,
            isCompactLayout: input.annotationContext.isCompactLayout
        )
        let summary = ObserveSegmentedChartAXModel(
            title: title,
            series: input.series,
            baselineSeries: input.baseline.series,
            comparisonLabel: input.baseline.comparisonLabel,
            baselineWarning: input.baseline.warning,
            unit: input.unit,
            xDomain: input.timeDomain,
            yDomain: ObserveChartGeometry.yDomain(
                values: combinedValues,
                threshold: input.config.thresholdRule?.directionalThreshold
            ),
            threshold: input.config.thresholdRule,
            annotations: annotationOverlay.clusters,
            unavailableAnnotationLabels: annotationOverlay.unavailableLabels,
            locale: input.annotationContext.locale
        ).makeSummary()

        return .loaded(
            TimeSeriesWidgetPresentation(
                series: input.series,
                baselineSeries: input.baseline.series,
                comparisonLabel: input.baseline.comparisonLabel,
                baselineWarning: input.baseline.warning,
                bucketStep: input.bucketStep,
                unit: input.unit,
                timeDomain: input.timeDomain,
                threshold: input.config.thresholdRule,
                annotationOverlay: annotationOverlay,
                aggregation: input.aggregation,
                subtitle: input.subtitle,
                accessibilitySummary: summary
            )
        )
    }
}
