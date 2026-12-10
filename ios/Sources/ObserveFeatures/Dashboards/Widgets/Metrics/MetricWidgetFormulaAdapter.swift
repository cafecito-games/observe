// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Deterministically ordered wrapper around a returned ``BatchMetricSeries``.
public struct FormulaOrderedSeries: Sendable, Hashable {
    public let series: BatchMetricSeries
    public let displayLabel: String
    public let canonicalID: String
    public let paletteIndex: Int
    public let strokePattern: ObserveChartStrokePattern
}

/// Extracted gap-preserving segments and data-integrity flag for one formula series.
public struct FormulaSegmentExtraction: Sendable, Equatable {
    public let segments: [ObserveChartLineSegment]
    public let sawNonFinite: Bool
}

/// Pure helpers translating evaluated ``BatchFormulaResult`` payloads into presentation-ready
/// series, scalars, sparklines, and prior-window comparisons across all six metric widget builders.
public enum MetricWidgetFormulaAdapter: Sendable {
    /// Returns `true` when `formula` contains no series or only explicit `nil` gaps.
    public static func isResultEmpty(_ formula: BatchFormulaResult) -> Bool {
        formula.series.isEmpty
            || formula.series.allSatisfy { series in
                series.value == nil && series.points.allSatisfy { $0.value == nil }
            }
    }

    /// Resolves the fallback label for an ungrouped formula series.
    public static func defaultSeriesLabel(
        widget: DashboardWidget,
        formula: BatchFormulaResult
    ) -> String {
        if let rawFormula = MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.formula) {
            return rawFormula
        }
        return formula.name
    }

    /// Formats a human-readable display label for a formula series, preserving `groupBy` order.
    public static func displayLabel(
        for series: BatchMetricSeries,
        defaultLabel: String,
        groupBy: [String]
    ) -> String {
        guard !series.labels.isEmpty else {
            return defaultLabel
        }
        let matchingKeys = groupBy.filter { series.labels[$0] != nil }
        let remainingKeys = series.labels.keys.filter { !matchingKeys.contains($0) }.sorted()
        let orderedKeys = matchingKeys + remainingKeys
        if orderedKeys.count == 1, let key = orderedKeys.first, let value = series.labels[key] {
            return value
        }
        return orderedKeys.compactMap { key in
            series.labels[key].map { "\(key)=\($0)" }
        }.joined(separator: ", ")
    }

    /// Computes a deterministic canonical identifier for one ``BatchMetricSeries``.
    public static func canonicalID(
        for series: BatchMetricSeries,
        formulaName: String
    ) -> String {
        guard !series.labels.isEmpty else {
            return formulaName
        }
        let encodedLabels = series.labels.keys.sorted().map { key in
            "\(key)=\(series.labels[key] ?? "")"
        }.joined(separator: ",")
        return "\(formulaName)|\(encodedLabels)"
    }

    /// Sorts returned formula series deterministically by `(displayLabel, canonicalID)` and assigns
    /// stable palette indices and stroke patterns.
    public static func orderedSeries(
        from formula: BatchFormulaResult,
        defaultLabel: String,
        groupBy: [String]
    ) -> [FormulaOrderedSeries] {
        let sorted = formula.series
            .map { series in
                (
                    series: series,
                    label: displayLabel(for: series, defaultLabel: defaultLabel, groupBy: groupBy),
                    id: canonicalID(for: series, formulaName: formula.name)
                )
            }
            .sorted { lhs, rhs in
                lhs.label != rhs.label ? lhs.label < rhs.label : lhs.id < rhs.id
            }

        return sorted.enumerated().map { index, item in
            FormulaOrderedSeries(
                series: item.series,
                displayLabel: item.label,
                canonicalID: item.id,
                paletteIndex: index,
                strokePattern: ObserveChartStrokePattern.pattern(at: index)
            )
        }
    }

    /// Resolves a single scalar value for one formula series (handling both `.scalar` and `.series` outputs).
    public static func summaryValue(
        for series: BatchMetricSeries,
        output: BatchMetricOutput,
        aggregation: MetricAggregation,
        windowSeconds: TimeInterval? = nil
    ) -> MetricScalarExtraction {
        switch output {
        case .scalar:
            guard let rawValue = series.value else {
                return .empty
            }
            return rawValue.isFinite ? .value(rawValue) : .nonFinite(aggregation)

        case .series:
            return reduceSeriesPoints(series.points, aggregation: aggregation, windowSeconds: windowSeconds)
        }
    }

    /// Resolves the previous-window scalar value for one formula series (`compare: previous_window`).
    public static func previousWindowValue(
        for series: BatchMetricSeries,
        aggregation: MetricAggregation
    ) -> MetricScalarExtraction {
        guard let rawValue = series.previousValue else {
            return .empty
        }
        return rawValue.isFinite ? .value(rawValue) : .nonFinite(aggregation)
    }

    /// Resolves a combined scalar value across all series in `formula` for `stat` and `meter` widgets.
    public static func combinedScalarValue(
        from formula: BatchFormulaResult,
        defaultLabel: String,
        aggregation: MetricAggregation,
        groupBy: [String],
        windowSeconds: TimeInterval? = nil,
        usePreviousWindow: Bool = false
    ) -> MetricScalarExtraction {
        let ordered = orderedSeries(from: formula, defaultLabel: defaultLabel, groupBy: groupBy)
        guard !ordered.isEmpty else {
            return .empty
        }

        var values: [Double] = []
        var sawNonFinite = false
        for item in ordered {
            let extraction: MetricScalarExtraction =
                usePreviousWindow
                ? previousWindowValue(for: item.series, aggregation: aggregation)
                : summaryValue(
                    for: item.series,
                    output: formula.output,
                    aggregation: aggregation,
                    windowSeconds: windowSeconds
                )
            switch extraction {
            case .value(let val):
                values.append(val)
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation, .empty:
                continue
            }
        }

        guard !values.isEmpty else {
            return sawNonFinite ? .nonFinite(aggregation) : .empty
        }
        return combineValues(values, aggregation: aggregation)
    }

    /// Extracts gap-preserving contiguous line segments from one formula series, breaking on
    /// explicit `nil` gaps, non-finite values, and timestamp gaps exceeding `step * 1.5`.
    public static func extractSegments(
        from series: BatchMetricSeries,
        step: TimeInterval,
        seriesIDPrefix: String
    ) -> FormulaSegmentExtraction {
        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        var sawNonFinite = false

        func flush() {
            guard !active.isEmpty else {
                return
            }
            segments.append(
                ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active)
            )
            active.removeAll(keepingCapacity: true)
        }

        for point in sortedPoints {
            guard let raw = point.value else {
                flush()
                continue
            }
            guard raw.isFinite else {
                sawNonFinite = true
                flush()
                continue
            }
            if MetricWidgetDataExtractor.exceedsGap(
                current: point.timestamp,
                previous: active.last?.timestamp,
                maxGap: maxGap
            ) {
                flush()
            }
            active.append(ObserveChartPoint(timestamp: point.timestamp, value: raw))
        }
        flush()
        return FormulaSegmentExtraction(segments: segments, sawNonFinite: sawNonFinite)
    }

    /// Builds gap-preserving sparkline segments from a `stat` widget's companion `.series` formula.
    public static func buildSparklineSegments(
        from formula: BatchFormulaResult,
        defaultLabel: String,
        aggregation: MetricAggregation,
        groupBy: [String],
        step: TimeInterval
    ) -> [ObserveChartLineSegment] {
        let ordered = orderedSeries(from: formula, defaultLabel: defaultLabel, groupBy: groupBy)
        guard let primarySeries = ordered.first else {
            return []
        }
        if ordered.count == 1 || !MetricWidgetResolvedConfig.additiveAggregations.contains(aggregation) {
            return extractSegments(
                from: primarySeries.series,
                step: step,
                seriesIDPrefix: "sparkline"
            ).segments
        }
        return buildSummedSparklineSegments(ordered: ordered, step: step)
    }

    /// Builds a concise card subtitle for a formula-backed `stat` or `meter` widget.
    public static func scalarSubtitle(
        aggregation: MetricAggregation,
        aggregationOrder: DashboardAggregationOrder?
    ) -> String {
        if let aggregationOrder {
            return "\(aggregation.rawValue) · \(aggregationOrder.rawValue)"
        }
        return aggregation.rawValue
    }
}

extension MetricWidgetFormulaAdapter {
    private static func reduceSeriesPoints(
        _ points: [BatchMetricPoint],
        aggregation: MetricAggregation,
        windowSeconds: TimeInterval?
    ) -> MetricScalarExtraction {
        let sorted = points.sorted { $0.timestamp < $1.timestamp }
        var finiteValues: [Double] = []
        var sawNonFinite = false

        for point in sorted {
            guard let raw = point.value else {
                continue
            }
            if raw.isFinite {
                finiteValues.append(raw)
            } else {
                sawNonFinite = true
            }
        }

        guard !finiteValues.isEmpty else {
            return sawNonFinite ? .nonFinite(aggregation) : .empty
        }
        if aggregation == .rate {
            guard let windowSeconds, windowSeconds.isFinite, windowSeconds > 0 else {
                return .empty
            }
            let rate = finiteValues.reduce(0, +) / windowSeconds
            return rate.isFinite ? .value(rate) : .nonFinite(aggregation)
        }
        guard let reduced = reduceFiniteValues(finiteValues, aggregation: aggregation), reduced.isFinite else {
            return .nonFinite(aggregation)
        }
        return .value(reduced)
    }

    private static func combineValues(
        _ values: [Double],
        aggregation: MetricAggregation
    ) -> MetricScalarExtraction {
        if values.count == 1, let only = values.first {
            return .value(only)
        }
        let combined: Double
        switch aggregation {
        case .sum, .count, .rate:
            combined = values.reduce(0, +)
        case .min:
            combined = values.min() ?? values[0]
        case .max:
            combined = values.max() ?? values[0]
        case .avg:
            combined = values.reduce(0, +) / Double(values.count)
        case .last, .p50, .p90, .p95, .p99:
            combined = values[0]
        }
        return combined.isFinite ? .value(combined) : .nonFinite(aggregation)
    }

    private static let percentileQuantiles: [MetricAggregation: Double] = [
        .p50: 0.50, .p90: 0.90, .p95: 0.95, .p99: 0.99,
    ]

    private static func reduceFiniteValues(_ values: [Double], aggregation: MetricAggregation) -> Double? {
        guard !values.isEmpty else { return nil }
        if let quantile = percentileQuantiles[aggregation] {
            return exactPercentile(values, quantile: quantile)
        }
        switch aggregation {
        case .count: return Double(values.count)
        case .last: return values.last
        case .min: return values.min()
        case .max: return values.max()
        case .sum: return values.reduce(0, +)
        case .avg: return values.reduce(0, +) / Double(values.count)
        case .rate, .p50, .p90, .p95, .p99: return nil
        }
    }

    private static func exactPercentile(_ values: [Double], quantile: Double) -> Double? {
        let sorted = values.sorted()
        guard sorted.count > 1 else { return sorted.first }
        let rank = quantile * Double(sorted.count - 1)
        let lower = Int(floor(rank))
        let upper = Int(ceil(rank))
        if lower == upper { return sorted[lower] }
        return sorted[lower] + (rank - Double(lower)) * (sorted[upper] - sorted[lower])
    }

    private static func buildSummedSparklineSegments(
        ordered: [FormulaOrderedSeries],
        step: TimeInterval
    ) -> [ObserveChartLineSegment] {
        var sumsByTimestamp: [Date: Double] = [:]
        var allTimestamps: Set<Date> = []
        for item in ordered {
            for point in item.series.points {
                allTimestamps.insert(point.timestamp)
                if let value = point.value, value.isFinite {
                    sumsByTimestamp[point.timestamp, default: 0] += value
                }
            }
        }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        func flush() {
            guard !active.isEmpty else { return }
            segments.append(ObserveChartLineSegment(id: "sparkline-\(segments.count)", points: active))
            active.removeAll(keepingCapacity: true)
        }
        for timestamp in allTimestamps.sorted() {
            guard let sum = sumsByTimestamp[timestamp], sum.isFinite else {
                flush()
                continue
            }
            let hasGap = MetricWidgetDataExtractor.exceedsGap(
                current: timestamp, previous: active.last?.timestamp, maxGap: maxGap)
            if hasGap {
                flush()
            }
            active.append(ObserveChartPoint(timestamp: timestamp, value: sum))
        }
        flush()
        return segments
    }
}
