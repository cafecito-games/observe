// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Deterministically ordered wrapper around a returned ``MetricSeries``.
public struct MetricOrderedSeries: Sendable, Hashable {
    public let series: MetricSeries
    public let displayLabel: String
    public let canonicalID: String
    public let paletteIndex: Int
    public let strokePattern: ObserveChartStrokePattern
}

/// Scalar extraction outcome distinguishing valid finite values from empty, missing-agg, or non-finite responses.
public enum MetricScalarExtraction: Sendable, Equatable {
    case value(Double)
    case empty
    case missingAggregation(MetricAggregation)
    case nonFinite(MetricAggregation)
}

/// Extracted gap-preserving segments and data-integrity flags for a single series.
public struct MetricSegmentExtraction: Sendable, Equatable {
    public let segments: [ObserveChartLineSegment]
    public let sawNonFinite: Bool
    public let sawOtherValues: Bool
}

/// Pure helpers for deterministic series ordering, gap-preserving extraction, and strict validation.
public enum MetricWidgetDataExtractor: Sendable {
    /// Returns `true` when `result` carries no series or every series has neither points nor summaries.
    public static func isResultEmpty(_ result: MetricQueryResult) -> Bool {
        result.series.isEmpty || result.series.allSatisfy { $0.points.isEmpty && $0.summary.isEmpty }
    }

    /// Formats a human-readable display label for a grouped series, preserving `groupBy` order.
    public static func displayLabel(for series: MetricSeries, groupBy: [String]) -> String {
        guard !series.labels.isEmpty else {
            return series.name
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

    /// Sorts returned series deterministically by `(displayLabel, series.id)` and assigns stable palette indices.
    public static func orderedSeries(
        from result: MetricQueryResult,
        groupBy: [String]
    ) -> [MetricOrderedSeries] {
        let sorted = result.series
            .map { (series: $0, label: displayLabel(for: $0, groupBy: groupBy)) }
            .sorted { lhs, rhs in
                lhs.label != rhs.label ? lhs.label < rhs.label : lhs.series.id < rhs.series.id
            }
        return sorted.enumerated().map { index, item in
            MetricOrderedSeries(
                series: item.series,
                displayLabel: item.label,
                canonicalID: item.series.id,
                paletteIndex: index,
                strokePattern: ObserveChartStrokePattern.pattern(at: index)
            )
        }
    }

    /// Resolves the authoritative window summary for one series and required `aggregation`.
    ///
    /// Prefers server-provided `series.summary[aggregation]`. Never substitutes another aggregation
    /// and never converts missing or non-finite values to zero.
    public static func summaryValue(
        for series: MetricSeries,
        aggregation: MetricAggregation
    ) -> MetricScalarExtraction {
        if series.points.isEmpty && series.summary.isEmpty {
            return .empty
        }
        if let serverSummary = series.summary[aggregation.rawValue] {
            return serverSummary.isFinite ? .value(serverSummary) : .nonFinite(aggregation)
        }

        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        var finiteValues: [Double] = []
        var sawNonFiniteForRequested = false
        var sawAnyValue = !series.summary.isEmpty

        for point in sortedPoints {
            if !point.values.isEmpty {
                sawAnyValue = true
            }
            if let raw = point.values[aggregation.rawValue] {
                if raw.isFinite {
                    finiteValues.append(raw)
                } else {
                    sawNonFiniteForRequested = true
                }
            }
        }

        if !finiteValues.isEmpty {
            if !series.summary.isEmpty && isPercentile(aggregation) {
                return .missingAggregation(aggregation)
            }
            if let reduced = reducePoints(finiteValues, aggregation: aggregation), reduced.isFinite {
                return .value(reduced)
            }
            return .nonFinite(aggregation)
        }
        if sawNonFiniteForRequested {
            return .nonFinite(aggregation)
        }
        return sawAnyValue ? .missingAggregation(aggregation) : .empty
    }

    /// Resolves a single scalar value across all series in `result` for `stat` and `meter` widgets.
    public static func combinedScalarValue(
        from result: MetricQueryResult,
        aggregation: MetricAggregation,
        groupBy: [String]
    ) -> MetricScalarExtraction {
        guard !isResultEmpty(result) else {
            return .empty
        }

        let ordered = orderedSeries(from: result, groupBy: groupBy)
        var values: [Double] = []
        var sawNonFinite = false
        var sawMissing = false

        for item in ordered {
            switch summaryValue(for: item.series, aggregation: aggregation) {
            case .value(let val):
                values.append(val)
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation:
                sawMissing = true
            case .empty:
                continue
            }
        }

        guard !values.isEmpty else {
            if sawNonFinite {
                return .nonFinite(aggregation)
            }
            return sawMissing ? .missingAggregation(aggregation) : .empty
        }
        return combineValues(values, aggregation: aggregation)
    }

    /// Extracts gap-preserving contiguous line segments for one series and `aggregation`.
    public static func extractSegments(
        from series: MetricSeries,
        aggregation: MetricAggregation,
        step: TimeInterval,
        seriesIDPrefix: String
    ) -> MetricSegmentExtraction {
        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        var sawNonFinite = false
        var sawOtherValues = !series.summary.isEmpty

        func flush() {
            guard !active.isEmpty else {
                return
            }
            segments.append(ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active))
            active.removeAll(keepingCapacity: true)
        }

        for point in sortedPoints {
            if !point.values.isEmpty {
                sawOtherValues = true
            }
            guard let raw = point.values[aggregation.rawValue] else {
                flush()
                continue
            }
            guard raw.isFinite else {
                sawNonFinite = true
                flush()
                continue
            }
            if exceedsGap(current: point.timestamp, previous: active.last?.timestamp, maxGap: maxGap) {
                flush()
            }
            active.append(ObserveChartPoint(timestamp: point.timestamp, value: raw))
        }
        flush()
        return MetricSegmentExtraction(segments: segments, sawNonFinite: sawNonFinite, sawOtherValues: sawOtherValues)
    }

    /// Formats a metric value using ``ObserveMetricValueFormatter`` with explicit unit precedence.
    public static func formatMetricValue(
        _ value: Double,
        unit: String?,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        ObserveMetricValueFormatter.format(value, unit: unit, locale: locale)
    }

    /// Formats a signed metric delta (for example, `"+120 ms"`, `"−45 ms"`, `"0 ms"`).
    public static func formatSignedMetricValue(
        _ value: Double,
        unit: String?,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "—"
        }
        if abs(value) < 1e-12 {
            return formatMetricValue(0, unit: unit, locale: locale)
        }
        let sign = value > 0 ? "+" : "−"
        return "\(sign)\(formatMetricValue(abs(value), unit: unit, locale: locale))"
    }

    /// Formats a signed percentage delta without emitting NaN/Inf (for example, `"+25%"`, `"−12.5%"`, `"0%"`).
    public static func formatSignedPercentage(
        _ percent: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard percent.isFinite else {
            return "—"
        }
        if abs(percent) < 0.05 {
            return "0%"
        }
        let sign = percent > 0 ? "+" : "−"
        let magnitude = abs(percent)
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = (magnitude >= 100 || abs(magnitude.rounded() - magnitude) < 0.05) ? 0 : 1
        let numberText = formatter.string(from: NSNumber(value: magnitude)) ?? String(magnitude)
        return "\(sign)\(numberText)%"
    }

    /// Builds a concise card subtitle summarizing aggregation, grouping, and top limit.
    public static func metadataSubtitle(
        aggregation: MetricAggregation,
        groupBy: [String],
        top: Int?
    ) -> String {
        var parts = [aggregation.rawValue]
        if !groupBy.isEmpty {
            parts.append("by \(groupBy.joined(separator: ", "))")
        }
        if let top, top > 0 {
            parts.append("top \(top)")
        }
        return parts.joined(separator: " · ")
    }
}

extension MetricWidgetDataExtractor {
    internal static func exceedsGap(current: Date, previous: Date?, maxGap: TimeInterval?) -> Bool {
        guard let previous, let maxGap else {
            return false
        }
        return current.timeIntervalSince(previous) > maxGap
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

    private static func reducePoints(_ values: [Double], aggregation: MetricAggregation) -> Double? {
        guard !values.isEmpty else {
            return nil
        }
        switch aggregation {
        case .last, .p50, .p90, .p95, .p99:
            return values.last
        case .min:
            return values.min()
        case .max:
            return values.max()
        case .sum, .count:
            return values.reduce(0, +)
        case .avg, .rate:
            return values.reduce(0, +) / Double(values.count)
        }
    }

    private static func isPercentile(_ aggregation: MetricAggregation) -> Bool {
        switch aggregation {
        case .p50, .p90, .p95, .p99:
            return true
        case .avg, .sum, .min, .max, .last, .count, .rate:
            return false
        }
    }
}
