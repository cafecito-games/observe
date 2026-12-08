// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Summarized metadata for a single plotted metric line, backing legend rendering and unit tests.
public struct MetricSeriesSummary: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let aggregation: MetricAggregation
    public let labels: [String: String]
    public let summaryValue: Double?
    public let formattedSummaryValue: String
    public let delta: ObserveChartDelta?
    public let percentChange: Double?
    public let pointCount: Int
    public let strokePattern: ObserveChartStrokePattern

    public init(
        id: String,
        label: String,
        aggregation: MetricAggregation,
        labels: [String: String],
        summaryValue: Double?,
        formattedSummaryValue: String,
        delta: ObserveChartDelta?,
        percentChange: Double?,
        pointCount: Int,
        strokePattern: ObserveChartStrokePattern
    ) {
        self.id = id
        self.label = label
        self.aggregation = aggregation
        self.labels = labels
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
        self.delta = delta
        self.percentChange = percentChange
        self.pointCount = pointCount
        self.strokePattern = strokePattern
    }
}

/// Complete chart and legend presentation derived from a ``MetricQueryResult`` and the active
/// ``MetricExplorerQuery``.
public struct MetricChartPresentation: Sendable {
    public let chartSeries: [ObserveChartSeries]
    public let seriesSummaries: [MetricSeriesSummary]
    public let unit: ObserveChartUnit
    public let rawUnit: String?
    public let timeDomain: ClosedRange<Date>
    public let accessibilityTitle: String

    public var isEmpty: Bool {
        chartSeries.isEmpty || chartSeries.allSatisfy { $0.points.isEmpty }
    }

    public init(
        chartSeries: [ObserveChartSeries],
        seriesSummaries: [MetricSeriesSummary],
        unit: ObserveChartUnit,
        rawUnit: String?,
        timeDomain: ClosedRange<Date>,
        accessibilityTitle: String
    ) {
        self.chartSeries = chartSeries
        self.seriesSummaries = seriesSummaries
        self.unit = unit
        self.rawUnit = rawUnit
        self.timeDomain = timeDomain
        self.accessibilityTitle = accessibilityTitle
    }
}

/// Converts Observe ``MetricQueryResult`` payloads into multi-series ``ObserveChart`` lines with
/// distinct colors, dash patterns, summary values, and change deltas over the queried window.
public enum MetricChartPresentationBuilder: Sendable {
    private struct BuiltLine {
        let chartSeries: ObserveChartSeries
        let summary: MetricSeriesSummary
    }

    private struct LineContext {
        let series: MetricSeries
        let sortedPoints: [MetricPoint]
        let baseLabel: String
        let aggregation: MetricAggregation
        let includeAggregationSuffix: Bool
        let seriesIndex: Int
        let rawUnit: String?
        let locale: Locale
    }

    public static func build(
        from result: MetricQueryResult,
        query: MetricExplorerQuery,
        metricInfo: MetricNameInfo? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricChartPresentation {
        let rawUnit = resolvedRawUnit(result: result, metricInfo: metricInfo)
        let effectiveAggregations = resolveAggregationsToPlot(result: result, query: query)
        let chartUnit = resolveChartUnit(rawUnit: rawUnit, aggregations: effectiveAggregations)
        let includeSuffix = effectiveAggregations.count > 1

        var builtLines: [BuiltLine] = []
        for series in result.series {
            let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
            let baseLabel = seriesDisplayLabel(for: series, groupByOrder: query.groupBy)

            for aggregation in effectiveAggregations {
                let context = LineContext(
                    series: series,
                    sortedPoints: sortedPoints,
                    baseLabel: baseLabel,
                    aggregation: aggregation,
                    includeAggregationSuffix: includeSuffix,
                    seriesIndex: builtLines.count,
                    rawUnit: rawUnit,
                    locale: locale
                )
                if let line = buildLine(context) {
                    builtLines.append(line)
                }
            }
        }

        let startDate = min(result.from, result.to)
        let endDate = max(result.from, result.to)
        let domain =
            startDate == endDate
            ? startDate...startDate.addingTimeInterval(max(result.step, 60))
            : startDate...endDate

        let metricTitle = query.metricName.isEmpty ? result.name : query.metricName
        let aggregationList = effectiveAggregations.map(\.rawValue).joined(separator: ", ")
        let accessibilityTitle =
            aggregationList.isEmpty ? metricTitle : "\(metricTitle) (\(aggregationList))"

        return MetricChartPresentation(
            chartSeries: builtLines.map(\.chartSeries),
            seriesSummaries: builtLines.map(\.summary),
            unit: chartUnit,
            rawUnit: rawUnit,
            timeDomain: domain,
            accessibilityTitle: accessibilityTitle
        )
    }

    /// Maps an Observe metric unit string (and active aggregations) to an ``ObserveChartUnit``.
    public static func resolveChartUnit(
        rawUnit: String?,
        aggregations: [MetricAggregation]
    ) -> ObserveChartUnit {
        if aggregations == [.count] {
            return .count
        }

        let trimmed = rawUnit?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let normalized = trimmed.lowercased()
        let isDimensionless =
            normalized.isEmpty || normalized == "none" || normalized == "1" || normalized == "count"

        if aggregations == [.rate] && isDimensionless {
            return .perSecond
        }

        switch normalized {
        case "", "none", "1", "count":
            return .count
        case "millisecond", "milliseconds", "ms":
            return .milliseconds
        case "second", "seconds", "s":
            return .seconds
        case "percent", "%":
            return .percent
        case "byte", "bytes", "b":
            return .bytes
        case "per_second", "/s", "1/s", "req/s":
            return .perSecond
        case "per_minute", "/min", "1/min":
            return .perMinute
        default:
            return .custom(trimmed)
        }
    }
}

extension MetricChartPresentationBuilder {
    private static func buildLine(_ context: LineContext) -> BuiltLine? {
        let points = extractChartPoints(from: context.sortedPoints, aggregation: context.aggregation)
        let summaryValue = resolvedSummaryValue(
            series: context.series,
            aggregation: context.aggregation,
            plottedPoints: points
        )
        guard !points.isEmpty || summaryValue != nil else {
            return nil
        }

        let displayName =
            context.includeAggregationSuffix
            ? "\(context.baseLabel) (\(context.aggregation.rawValue))"
            : context.baseLabel
        let uniqueID = "\(context.series.id)::\(context.aggregation.rawValue)::\(context.seriesIndex)"
        let pattern = ObserveChartStrokePattern.pattern(at: context.seriesIndex)
        let deltaInfo = computeDelta(
            points: points, rawUnit: context.rawUnit, aggregations: [context.aggregation], locale: context.locale
        )
        let formattedSummary =
            summaryValue.map {
                formatSummaryValue(
                    $0, rawUnit: context.rawUnit, aggregation: context.aggregation, locale: context.locale)
            } ?? "—"

        return BuiltLine(
            chartSeries: ObserveChartSeries(
                id: uniqueID,
                name: displayName,
                points: points,
                color: ObserveColors.chartSeries(at: context.seriesIndex),
                strokePattern: pattern,
                showAreaFill: false,
                showTerminalPoint: true,
                summaryValue: summaryValue,
                delta: deltaInfo.delta
            ),
            summary: MetricSeriesSummary(
                id: uniqueID,
                label: displayName,
                aggregation: context.aggregation,
                labels: context.series.labels,
                summaryValue: summaryValue,
                formattedSummaryValue: formattedSummary,
                delta: deltaInfo.delta,
                percentChange: deltaInfo.percentChange,
                pointCount: points.count,
                strokePattern: pattern
            )
        )
    }

    private static func extractChartPoints(
        from sortedPoints: [MetricPoint],
        aggregation: MetricAggregation
    ) -> [ObserveChartPoint] {
        sortedPoints.compactMap { point in
            guard let value = point.value(for: aggregation), value.isFinite else {
                return nil
            }
            return ObserveChartPoint(timestamp: point.timestamp, value: value)
        }
    }

    private static func resolvedSummaryValue(
        series: MetricSeries,
        aggregation: MetricAggregation,
        plottedPoints: [ObserveChartPoint]
    ) -> Double? {
        if let serverSummary = series.summary[aggregation.rawValue], serverSummary.isFinite {
            return serverSummary
        }
        return plottedPoints.last?.value
    }

    private static func resolvedRawUnit(
        result: MetricQueryResult,
        metricInfo: MetricNameInfo?
    ) -> String? {
        if let seriesUnit = result.series.compactMap(\.unit).first(where: { !$0.isEmpty }) {
            return seriesUnit
        }
        if let infoUnit = metricInfo?.unit, !infoUnit.isEmpty {
            return infoUnit
        }
        return nil
    }

    private static func resolveAggregationsToPlot(
        result: MetricQueryResult,
        query: MetricExplorerQuery
    ) -> [MetricAggregation] {
        if !query.aggregations.isEmpty {
            return query.aggregations
        }
        let discovered = Set(
            result.series.flatMap { series in
                series.points.flatMap { Array($0.values.keys) } + Array(series.summary.keys)
            }
        )
        let matched = MetricAggregationPolicy.allSupportedOrder.filter {
            discovered.contains($0.rawValue)
        }
        return matched.isEmpty ? [.avg] : matched
    }

    private static func seriesDisplayLabel(
        for series: MetricSeries,
        groupByOrder: [String]
    ) -> String {
        guard !series.labels.isEmpty else {
            return series.name
        }

        let matchingGroupKeys = groupByOrder.filter { series.labels[$0] != nil }
        let remainingKeys = series.labels.keys.filter { !matchingGroupKeys.contains($0) }.sorted()
        let orderedKeys = matchingGroupKeys + remainingKeys

        if orderedKeys.count == 1, let key = orderedKeys.first, let value = series.labels[key] {
            return value
        }

        return orderedKeys.compactMap { key in
            series.labels[key].map { "\(key)=\($0)" }
        }.joined(separator: ", ")
    }

    private static func computeDelta(
        points: [ObserveChartPoint],
        rawUnit: String?,
        aggregations: [MetricAggregation],
        locale: Locale
    ) -> (delta: ObserveChartDelta?, percentChange: Double?) {
        guard points.count >= 2, let first = points.first, let last = points.last else {
            return (nil, nil)
        }

        let difference = last.value - first.value
        let epsilon = 1e-9

        if abs(first.value) > epsilon {
            let percent = (difference / abs(first.value)) * 100.0
            let severity: ObserveSeverity =
                percent >= 25 ? .critical : (percent >= 10 ? .warning : .neutral)
            return (ObserveChartDelta.percentage(percent, severity: severity), percent)
        }

        if abs(last.value) <= epsilon {
            return (ObserveChartDelta.percentage(0, severity: .neutral), 0)
        }

        let effectiveUnit = resolvedFormatterUnit(
            rawUnit: rawUnit,
            aggregation: aggregations.first ?? .avg
        )
        let formattedMagnitude = ObserveMetricValueFormatter.format(
            abs(difference),
            unit: effectiveUnit,
            locale: locale
        )
        let sign = difference > 0 ? "+" : "−"
        let severity: ObserveSeverity = difference > 0 ? .critical : .neutral
        return (ObserveChartDelta(label: "\(sign)\(formattedMagnitude)", severity: severity), nil)
    }

    private static func formatSummaryValue(
        _ value: Double,
        rawUnit: String?,
        aggregation: MetricAggregation,
        locale: Locale
    ) -> String {
        let effectiveUnit = resolvedFormatterUnit(rawUnit: rawUnit, aggregation: aggregation)
        return ObserveMetricValueFormatter.format(value, unit: effectiveUnit, locale: locale)
    }

    private static func resolvedFormatterUnit(
        rawUnit: String?,
        aggregation: MetricAggregation
    ) -> String? {
        if aggregation == .count {
            return nil
        }
        let isUnitless = rawUnit == nil || rawUnit?.isEmpty == true
        if aggregation == .rate && isUnitless {
            return "per_second"
        }
        return rawUnit
    }
}
