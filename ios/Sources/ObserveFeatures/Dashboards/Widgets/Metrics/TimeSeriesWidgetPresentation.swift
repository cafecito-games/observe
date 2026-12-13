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
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for `timeseries` dashboard widgets.
public enum TimeSeriesWidgetPresentationBuilder: Sendable {
    internal struct BuildContext {
        let widget: DashboardWidget
        let widgetPlan: DashboardWidgetPlan?
        let config: MetricWidgetResolvedConfig
        let baselineError: ObserveError?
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

    private struct LogSeriesInput {
        let index: Int
        let label: String
        let points: [Date: Double]
        let step: TimeInterval
        let config: MetricWidgetResolvedConfig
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
        let aggregation: MetricAggregation
        let subtitle: String
        let locale: Locale
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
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

        let context = BuildContext(
            widget: widget,
            widgetPlan: widgetPlan,
            config: config,
            baselineError: baselineError,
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
                aggregation: context.config.aggregation,
                subtitle: subtitle,
                locale: context.locale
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

    private static func buildFromLogs(
        context: BuildContext,
        primary: LogPage,
        previousWindow: LogPage?,
        bucketStep: TimeInterval?
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        let step = bucketStep.flatMap { ($0.isFinite && $0 > 0) ? $0 : nil } ?? 60
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(
            from: primary,
            groupBy: context.config.groupBy,
            bucketStep: step
        )
        guard !bucketed.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let builtSeries = bucketed.enumerated().map { index, item in
            let logInput = LogSeriesInput(
                index: index,
                label: item.label,
                points: item.points,
                step: step,
                config: context.config,
                locale: context.locale
            )
            return makeLogSeries(logInput)
        }
        let allDates = builtSeries.flatMap { $0.allPoints.map(\.timestamp) }
        let effectiveWindow = plannedLogWindow(from: context.widgetPlan) ?? context.config.resolvedWindow
        let timeDomain = effectiveWindow.map { $0.from...$0.to } ?? ObserveChartGeometry.xDomain(dates: allDates)
        let baseline = buildLogBaseline(
            context: context,
            currentSeries: builtSeries,
            previousWindow: previousWindow,
            bucketStep: step,
            timeDomain: timeDomain
        )
        let chartUnit =
            context.config.widgetUnit.map {
                MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: [])
            } ?? .count
        let finalInput = FinalizeInput(
            widget: context.widget,
            series: builtSeries,
            baseline: baseline,
            bucketStep: step,
            unit: chartUnit,
            timeDomain: timeDomain,
            config: context.config,
            aggregation: .count,
            subtitle: "logs",
            locale: context.locale
        )
        return finalizeLoaded(finalInput)
    }

    private static func plannedLogWindow(from widgetPlan: DashboardWidgetPlan?) -> DashboardAbsoluteWindow? {
        guard case .executable(let execution) = widgetPlan?.state,
            case .log(let logRequest) = execution.primaryRequest
        else {
            return nil
        }
        return logRequest.window
    }

    private static func makeLogSeries(_ input: LogSeriesInput) -> ObserveSegmentedChartSeries {
        let maxGap = input.step * 1.5
        let sorted = input.points.sorted { $0.key < $1.key }
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []

        for (timestamp, count) in sorted {
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: timestamp,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                segments.append(ObserveChartLineSegment(id: "\(input.label)-seg-\(segments.count)", points: active))
                active.removeAll(keepingCapacity: true)
            }
            active.append(ObserveChartPoint(timestamp: timestamp, value: count))
        }
        if !active.isEmpty {
            segments.append(ObserveChartLineSegment(id: "\(input.label)-seg-\(segments.count)", points: active))
        }

        let total = input.points.values.reduce(0, +)
        return ObserveSegmentedChartSeries(
            id: input.label,
            name: input.label,
            segments: segments,
            color: ObserveColors.chartSeries(at: input.index),
            strokePattern: ObserveChartStrokePattern.pattern(at: input.index),
            summaryValue: total,
            formattedSummaryValue: MetricWidgetDataExtractor.formatMetricValue(
                total,
                unit: input.config.widgetUnit,
                locale: input.locale
            )
        )
    }

    internal static func finalizeLoaded(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let combinedValues =
            input.series.flatMap { $0.allPoints.map(\.value) }
            + input.baseline.series.flatMap { $0.allPoints.map(\.value) }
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
            locale: input.locale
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
                aggregation: input.aggregation,
                subtitle: input.subtitle,
                accessibilitySummary: summary
            )
        )
    }
}
