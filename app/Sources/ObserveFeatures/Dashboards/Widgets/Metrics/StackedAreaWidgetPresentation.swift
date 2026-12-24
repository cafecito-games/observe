// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `stacked_area` dashboard widget.
public struct StackedAreaWidgetPresentation: Sendable, Equatable {
    public let series: [ObserveStackedAreaSeries]
    public let unit: ObserveChartUnit
    public let stackMode: ObserveStackedAreaMode
    public let coverage: ObserveStackedAreaCoverage
    public let zeroTotalTimestamps: Set<Date>
    public let bucketStep: TimeInterval?
    public let expectedSeriesCount: Int
    public let timeDomain: ClosedRange<Date>
    public let threshold: ObserveChartThresholdRule?
    public let aggregation: MetricAggregation
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        series: [ObserveStackedAreaSeries],
        unit: ObserveChartUnit,
        stackMode: ObserveStackedAreaMode = .absolute,
        coverage: ObserveStackedAreaCoverage = .complete,
        zeroTotalTimestamps: Set<Date> = [],
        bucketStep: TimeInterval? = nil,
        expectedSeriesCount: Int? = nil,
        timeDomain: ClosedRange<Date>,
        threshold: ObserveChartThresholdRule? = nil,
        aggregation: MetricAggregation,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.series = series
        self.unit = unit
        self.stackMode = stackMode
        self.coverage = coverage
        self.zeroTotalTimestamps = zeroTotalTimestamps
        self.bucketStep = bucketStep
        self.expectedSeriesCount = max(series.count, expectedSeriesCount ?? series.count)
        self.timeDomain = timeDomain
        self.threshold = threshold
        self.aggregation = aggregation
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for `stacked_area` dashboard widgets.
///
/// Enforces additive aggregations (`sum`, `count`, `rate`), optional 100% bucket normalization
/// with fail-closed negative rejection, deterministic bottom-to-top stacking order by sorted
/// series identity, and strict gap preservation without interpolating across missing buckets.
public enum StackedAreaWidgetPresentationBuilder: Sendable {
    private struct ExtractedStackInputs {
        let inputs: [ObserveStackedAreaInputSeries]
        let totalSeriesCount: Int
        let allTimestamps: Set<Date>
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    internal struct StackBuildRequest {
        let widget: DashboardWidget
        let inputs: [ObserveStackedAreaInputSeries]
        let expectedSeriesCount: Int
        let allKnownTimestamps: [Date]
        let bucketStep: TimeInterval?
        let unit: ObserveChartUnit
        let resolveTimeDomain: ([Date]) -> ClosedRange<Date>
        let config: MetricWidgetResolvedConfig
        let aggregation: MetricAggregation
        let baseSubtitle: String
        let locale: Locale
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        if let thresholdError = validatePercentThreshold(for: widget) {
            return thresholdError
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No stacked data", subtitle: "No matching samples in this time range.")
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
                message: "Stacked area widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        let effectiveAgg = config.explicitAggregation ?? config.aggregation
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(effectiveAgg) else {
            let reason =
                "Stacked area requires an additive aggregation (sum, count, or rate), "
                + "not '\(effectiveAgg.rawValue)'."
            return .dataError(title: "Non-additive aggregation", message: reason)
        }
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No stacked data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractInputs(primary: primary, config: config, aggregation: effectiveAgg, locale: locale)
        guard !extracted.inputs.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: extracted.sawOtherValues,
                aggregation: effectiveAgg
            )
        }

        return stackAndFinalize(
            StackBuildRequest(
                widget: widget,
                inputs: extracted.inputs,
                expectedSeriesCount: extracted.totalSeriesCount,
                allKnownTimestamps: Array(extracted.allTimestamps),
                bucketStep: primary.step,
                unit: config.chartUnit(from: primary, aggregations: [effectiveAgg]),
                resolveTimeDomain: { config.timeDomain(from: primary, fallbackDates: $0) },
                config: config,
                aggregation: effectiveAgg,
                baseSubtitle: MetricWidgetDataExtractor.metadataSubtitle(
                    aggregation: effectiveAgg,
                    groupBy: config.groupBy,
                    top: config.top
                ),
                locale: locale
            )
        )
    }

    private static func extractInputs(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig,
        aggregation: MetricAggregation,
        locale: Locale
    ) -> ExtractedStackInputs {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        let formatterUnit = config.formatterUnit(from: primary, aggregation: aggregation)
        var inputs: [ObserveStackedAreaInputSeries] = []
        var allTimestamps: Set<Date> = []
        var sawNonFinite = false
        var sawOtherValues = false

        for item in ordered {
            let extracted = extractSingleInput(
                item: item,
                aggregation: aggregation,
                formatterUnit: formatterUnit,
                locale: locale
            )
            allTimestamps.formUnion(extracted.timestamps)
            sawNonFinite = sawNonFinite || extracted.sawNonFinite
            sawOtherValues = sawOtherValues || extracted.sawOtherValues
            if let input = extracted.input {
                inputs.append(input)
            }
        }
        return ExtractedStackInputs(
            inputs: inputs,
            totalSeriesCount: ordered.count,
            allTimestamps: allTimestamps,
            sawNonFinite: sawNonFinite,
            sawOtherValues: sawOtherValues
        )
    }
}

extension StackedAreaWidgetPresentationBuilder {
    private struct SingleInputExtraction {
        let input: ObserveStackedAreaInputSeries?
        let timestamps: [Date]
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    private struct PointScan {
        let valuesByTimestamp: [Date: Double]
        let timestamps: [Date]
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    private struct SummaryResolution {
        let value: Double?
        let sawNonFinite: Bool
        let sawMissing: Bool
    }

    private static func extractSingleInput(
        item: MetricOrderedSeries,
        aggregation: MetricAggregation,
        formatterUnit: String?,
        locale: Locale
    ) -> SingleInputExtraction {
        let scan = scanSeriesPoints(item.series, aggregation: aggregation)
        let summary = resolveSummary(for: item.series, aggregation: aggregation)
        let sawNonFinite = scan.sawNonFinite || summary.sawNonFinite
        let sawOtherValues = scan.sawOtherValues || summary.sawMissing

        guard !scan.valuesByTimestamp.isEmpty else {
            return SingleInputExtraction(
                input: nil,
                timestamps: scan.timestamps,
                sawNonFinite: sawNonFinite,
                sawOtherValues: sawOtherValues
            )
        }
        let formatted = summary.value.map {
            MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
        }
        let input = ObserveStackedAreaInputSeries(
            id: item.canonicalID,
            name: item.displayLabel,
            valuesByTimestamp: scan.valuesByTimestamp,
            color: ObserveColors.chartSeries(at: item.paletteIndex),
            strokePattern: item.strokePattern,
            summaryValue: summary.value,
            formattedSummaryValue: formatted
        )
        return SingleInputExtraction(
            input: input,
            timestamps: scan.timestamps,
            sawNonFinite: sawNonFinite,
            sawOtherValues: sawOtherValues
        )
    }

    private static func scanSeriesPoints(_ series: MetricSeries, aggregation: MetricAggregation) -> PointScan {
        var valuesByTimestamp: [Date: Double] = [:]
        var timestamps: [Date] = []
        var sawNonFinite = false
        var sawOtherValues = !series.summary.isEmpty
        for point in series.points {
            timestamps.append(point.timestamp)
            if !point.values.isEmpty {
                sawOtherValues = true
            }
            if let raw = point.values[aggregation.rawValue] {
                if raw.isFinite {
                    valuesByTimestamp[point.timestamp] = raw
                } else {
                    sawNonFinite = true
                }
            }
        }
        return PointScan(
            valuesByTimestamp: valuesByTimestamp,
            timestamps: timestamps,
            sawNonFinite: sawNonFinite,
            sawOtherValues: sawOtherValues
        )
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
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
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
        return .empty(title: "No stacked data", subtitle: "No matching samples in this time range.")
    }

    private static func buildFromLogs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        bucketStep: TimeInterval?,
        locale: Locale
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        let step = bucketStep.flatMap { ($0.isFinite && $0 > 0) ? $0 : nil } ?? 60
        let groupKeys = config.groupBy.isEmpty ? ["level"] : config.groupBy
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(
            from: primary,
            groupBy: groupKeys,
            bucketStep: step
        )
        guard !bucketed.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let inputs: [ObserveStackedAreaInputSeries] = bucketed.enumerated().map { index, item in
            let total = item.points.values.reduce(0, +)
            return ObserveStackedAreaInputSeries(
                id: item.label,
                name: item.label,
                valuesByTimestamp: item.points,
                color: ObserveColors.chartSeries(at: index),
                strokePattern: ObserveChartStrokePattern.pattern(at: index),
                summaryValue: total,
                formattedSummaryValue: MetricWidgetDataExtractor.formatMetricValue(
                    total,
                    unit: config.widgetUnit,
                    locale: locale
                )
            )
        }
        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count

        return stackAndFinalize(
            StackBuildRequest(
                widget: widget,
                inputs: inputs,
                expectedSeriesCount: inputs.count,
                allKnownTimestamps: [],
                bucketStep: step,
                unit: chartUnit,
                resolveTimeDomain: { allDates in
                    config.resolvedWindow.map { $0.from...$0.to }
                        ?? ObserveChartGeometry.xDomain(dates: allDates)
                },
                config: config,
                aggregation: .count,
                baseSubtitle: "logs",
                locale: locale
            )
        )
    }
}
