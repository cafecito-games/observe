// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `timeseries` dashboard widget.
public struct TimeSeriesWidgetPresentation: Sendable, Equatable {
    public let series: [ObserveSegmentedChartSeries]
    public let unit: ObserveChartUnit
    public let timeDomain: ClosedRange<Date>
    public let threshold: ObserveChartThresholdRule?
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for `timeseries` dashboard widgets.
public enum TimeSeriesWidgetPresentationBuilder: Sendable {
    private struct ExtractedSeriesBundle {
        let series: [ObserveSegmentedChartSeries]
        let sawNonFinite: Bool
        let sawOtherValues: Bool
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

        switch data {
        case .metric(let primary, _):
            return buildFromMetric(widget: widget, config: config, primary: primary, locale: locale)
        case .formula(let formulaData):
            return buildFromFormula(widget: widget, config: config, formulaData: formulaData, locale: locale)
        case .log(let primary, _, let bucketStep):
            return buildFromLogs(
                widget: widget,
                config: config,
                primary: primary,
                bucketStep: bucketStep,
                locale: locale
            )
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "Time-series widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractMetricSeries(primary: primary, config: config, locale: locale)
        guard !extracted.series.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: extracted.sawOtherValues,
                aggregation: config.aggregation
            )
        }

        let chartUnit = config.chartUnit(from: primary, aggregations: [config.aggregation])
        let allDates = extracted.series.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = config.timeDomain(from: primary, fallbackDates: allDates)
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: config.aggregation,
            groupBy: config.groupBy,
            top: config.top
        )

        return finalizeLoaded(
            FinalizeInput(
                widget: widget,
                series: extracted.series,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: config,
                aggregation: config.aggregation,
                subtitle: subtitle,
                locale: locale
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
        var builtSeries: [ObserveSegmentedChartSeries] = []
        var sawNonFinite = false
        var sawOtherValues = false

        for item in ordered {
            let seg = MetricWidgetDataExtractor.extractSegments(
                from: item.series,
                aggregation: config.aggregation,
                step: primary.step,
                seriesIDPrefix: item.canonicalID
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
            builtSeries.append(
                ObserveSegmentedChartSeries(
                    id: item.canonicalID,
                    name: item.displayLabel,
                    segments: seg.segments,
                    color: ObserveColors.chartSeries(at: item.paletteIndex),
                    strokePattern: item.strokePattern,
                    summaryValue: summary.value,
                    formattedSummaryValue: formatted
                )
            )
        }

        return ExtractedSeriesBundle(series: builtSeries, sawNonFinite: sawNonFinite, sawOtherValues: sawOtherValues)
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
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        bucketStep: TimeInterval?,
        locale: Locale
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        let step = bucketStep.flatMap { ($0.isFinite && $0 > 0) ? $0 : nil } ?? 60
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(
            from: primary,
            groupBy: config.groupBy,
            bucketStep: step
        )
        guard !bucketed.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let builtSeries = bucketed.enumerated().map { index, item in
            makeLogSeries(
                LogSeriesInput(
                    index: index,
                    label: item.label,
                    points: item.points,
                    step: step,
                    config: config,
                    locale: locale
                )
            )
        }
        let allDates = builtSeries.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = config.resolvedWindow.map { $0.from...$0.to } ?? ObserveChartGeometry.xDomain(dates: allDates)
        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count

        return finalizeLoaded(
            FinalizeInput(
                widget: widget,
                series: builtSeries,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: config,
                aggregation: .count,
                subtitle: "logs",
                locale: locale
            )
        )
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
        let summary = ObserveSegmentedChartAXModel(
            title: title,
            series: input.series,
            unit: input.unit,
            xDomain: input.timeDomain,
            yDomain: ObserveChartGeometry.yDomain(
                values: input.series.flatMap { $0.allPoints.map(\.value) },
                threshold: input.config.thresholdRule?.directionalThreshold
            ),
            threshold: input.config.thresholdRule,
            locale: input.locale
        ).makeSummary()

        return .loaded(
            TimeSeriesWidgetPresentation(
                series: input.series,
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
