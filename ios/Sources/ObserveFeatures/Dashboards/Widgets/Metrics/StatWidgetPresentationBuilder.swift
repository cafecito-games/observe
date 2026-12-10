// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure presentation builder for `stat` metric (and log-count) dashboard widgets.
public enum StatWidgetPresentationBuilder: Sendable {
    internal struct BuildContext {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let locale: Locale
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        let context = BuildContext(widget: widget, config: config, locale: locale)

        guard let data else {
            return .empty(title: "No metric data", subtitle: "No matching samples in this time range.")
        }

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
                message: "Stat widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        context: BuildContext,
        primary: MetricQueryResult,
        previousWindow: MetricQueryResult?
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        let extraction = MetricWidgetDataExtractor.combinedScalarValue(
            from: primary,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy
        )

        switch extraction {
        case .value(let currentValue):
            return makeMetricLoaded(
                context: context,
                currentValue: currentValue,
                primary: primary,
                previousWindow: previousWindow
            )
        case .empty:
            return .empty(title: "No metric data", subtitle: "No matching samples in this time range.")
        case .missingAggregation(let agg):
            return .dataError(
                title: "Missing aggregation",
                message: "Metric response did not include requested aggregation '\(agg.rawValue)'."
            )
        case .nonFinite(let agg):
            return .dataError(
                title: "Invalid metric data",
                message: "Metric response contained non-finite values for '\(agg.rawValue)'."
            )
        }
    }

    private static func makeMetricLoaded(
        context: BuildContext,
        currentValue: Double,
        primary: MetricQueryResult,
        previousWindow: MetricQueryResult?
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        let agg = context.config.aggregation
        let formatterUnit = context.config.formatterUnit(from: primary, aggregation: agg)
        let chartUnit = context.config.chartUnit(from: primary, aggregations: [agg])
        let formattedValue = MetricWidgetDataExtractor.formatMetricValue(
            currentValue,
            unit: formatterUnit,
            locale: context.locale
        )
        let severity = context.config.severity(for: currentValue)
        let comparison = buildMetricComparison(
            context: context,
            currentValue: currentValue,
            previousWindow: previousWindow,
            formatterUnit: formatterUnit
        )
        let sparklineSegments =
            context.widget.sparkline ? buildSparklineSegments(from: primary, config: context.config) : []
        let dates = sparklineSegments.flatMap { $0.points.map(\.timestamp) }
        let sparklineDomain =
            sparklineSegments.isEmpty ? nil : context.config.timeDomain(from: primary, fallbackDates: dates)
        let summary = buildAccessibilitySummary(
            formattedValue: formattedValue,
            severity: severity,
            comparison: comparison
        )

        return .loaded(
            StatWidgetPresentation(
                value: currentValue,
                formattedValue: formattedValue,
                aggregation: agg,
                unit: chartUnit,
                severity: severity,
                comparison: comparison,
                sparklineSegments: sparklineSegments,
                sparklineTimeDomain: sparklineDomain,
                subtitle: agg.rawValue,
                accessibilitySummary: summary
            )
        )
    }

    private static func buildFromLogs(
        context: BuildContext,
        primary: LogPage,
        previousWindow: LogPage?,
        bucketStep: TimeInterval?
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        guard !primary.logs.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let currentValue = Double(primary.logs.count)
        let unit = context.config.widgetUnit
        let formattedValue = MetricWidgetDataExtractor.formatMetricValue(
            currentValue,
            unit: unit,
            locale: context.locale
        )
        let severity = context.config.severity(for: currentValue)
        let comparison = buildLogComparison(
            context: context,
            currentValue: currentValue,
            previousWindow: previousWindow
        )
        let spark = buildLogSparkline(context: context, primary: primary, bucketStep: bucketStep)
        let chartUnit =
            unit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) } ?? .count

        return .loaded(
            StatWidgetPresentation(
                value: currentValue,
                formattedValue: formattedValue,
                aggregation: .count,
                unit: chartUnit,
                severity: severity,
                comparison: comparison,
                sparklineSegments: spark.segments,
                sparklineTimeDomain: spark.domain,
                subtitle: "logs",
                accessibilitySummary: buildAccessibilitySummary(
                    formattedValue: formattedValue,
                    severity: severity,
                    comparison: comparison
                )
            )
        )
    }

    private static func buildMetricComparison(
        context: BuildContext,
        currentValue: Double,
        previousWindow: MetricQueryResult?,
        formatterUnit: String?
    ) -> StatComparisonPresentation? {
        guard context.widget.compare == .previousWindow else {
            return nil
        }
        guard let previousWindow else {
            return .unavailable(label: "Prior window unavailable")
        }
        switch MetricWidgetDataExtractor.combinedScalarValue(
            from: previousWindow,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy
        ) {
        case .value(let previousValue):
            return .delta(
                StatComparisonDelta.make(
                    current: currentValue,
                    previous: previousValue,
                    unit: formatterUnit,
                    locale: context.locale
                )
            )
        case .empty:
            return .unavailable(label: "No prior window data")
        case .missingAggregation, .nonFinite:
            return .unavailable(label: "Prior window unavailable")
        }
    }

    private static func buildLogComparison(
        context: BuildContext,
        currentValue: Double,
        previousWindow: LogPage?
    ) -> StatComparisonPresentation? {
        guard context.widget.compare == .previousWindow else {
            return nil
        }
        guard let previousWindow else {
            return .unavailable(label: "Prior window unavailable")
        }
        if previousWindow.hasMore {
            return .unavailable(label: "Prior window truncated")
        }
        return .delta(
            StatComparisonDelta.make(
                current: currentValue,
                previous: Double(previousWindow.logs.count),
                unit: context.config.widgetUnit,
                locale: context.locale
            )
        )
    }
}

extension StatWidgetPresentationBuilder {
    private static func buildLogSparkline(
        context: BuildContext,
        primary: LogPage,
        bucketStep: TimeInterval?
    ) -> (segments: [ObserveChartLineSegment], domain: ClosedRange<Date>?) {
        guard context.widget.sparkline else {
            return ([], nil)
        }
        let step = bucketStep ?? 60
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(from: primary, groupBy: [], bucketStep: step)
        let points = (bucketed.first?.points ?? [:])
            .sorted { $0.key < $1.key }
            .map { ObserveChartPoint(timestamp: $0.key, value: $0.value) }
        let segments = points.isEmpty ? [] : [ObserveChartLineSegment(id: "logs-0", points: points)]
        let domain =
            context.config.resolvedWindow.map { $0.from...$0.to }
            ?? (points.isEmpty ? nil : ObserveChartGeometry.xDomain(dates: points.map(\.timestamp)))
        return (segments, domain)
    }

    private static func buildSparklineSegments(
        from result: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> [ObserveChartLineSegment] {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: result, groupBy: config.groupBy)
        guard let primarySeries = ordered.first else {
            return []
        }
        if ordered.count == 1 || !MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) {
            return MetricWidgetDataExtractor.extractSegments(
                from: primarySeries.series,
                aggregation: config.aggregation,
                step: result.step,
                seriesIDPrefix: "sparkline"
            ).segments
        }
        return buildSummedSparklineSegments(ordered: ordered, aggregation: config.aggregation, step: result.step)
    }

    private static func buildSummedSparklineSegments(
        ordered: [MetricOrderedSeries],
        aggregation: MetricAggregation,
        step: TimeInterval
    ) -> [ObserveChartLineSegment] {
        var sumsByTimestamp: [Date: Double] = [:]
        var allTimestamps: Set<Date> = []
        for item in ordered {
            for point in item.series.points {
                allTimestamps.insert(point.timestamp)
                if let value = point.values[aggregation.rawValue], value.isFinite {
                    sumsByTimestamp[point.timestamp, default: 0] += value
                }
            }
        }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        for timestamp in allTimestamps.sorted() {
            guard let sum = sumsByTimestamp[timestamp], sum.isFinite else {
                if !active.isEmpty {
                    segments.append(ObserveChartLineSegment(id: "sparkline-\(segments.count)", points: active))
                    active.removeAll(keepingCapacity: true)
                }
                continue
            }
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: timestamp,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                segments.append(ObserveChartLineSegment(id: "sparkline-\(segments.count)", points: active))
                active.removeAll(keepingCapacity: true)
            }
            active.append(ObserveChartPoint(timestamp: timestamp, value: sum))
        }
        if !active.isEmpty {
            segments.append(ObserveChartLineSegment(id: "sparkline-\(segments.count)", points: active))
        }
        return segments
    }

    internal static func buildAccessibilitySummary(
        formattedValue: String,
        severity: ObserveSeverity,
        comparison: StatComparisonPresentation?
    ) -> String {
        var parts = [formattedValue]
        if let comparison {
            switch comparison {
            case .delta(let delta):
                parts.append(delta.accessibilityDescription)
            case .unavailable(let label):
                parts.append(label)
            }
        }
        if severity != .neutral {
            parts.append(severity.accessibilityLabel.lowercased())
        }
        return parts.joined(separator: ", ")
    }
}
