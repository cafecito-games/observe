// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `histogram` dashboard widget.
public struct HistogramWidgetPresentation: Sendable, Equatable {
    public let chartModel: ObserveDistributionHistogramModel
    public let unit: ObserveChartUnit
    public let totalSampleCount: Int64
    public let rawBucketCount: Int
    public let displayBinCount: Int
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        chartModel: ObserveDistributionHistogramModel,
        unit: ObserveChartUnit,
        totalSampleCount: Int64,
        rawBucketCount: Int,
        displayBinCount: Int,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.chartModel = chartModel
        self.unit = unit
        self.totalSampleCount = totalSampleCount
        self.rawBucketCount = rawBucketCount
        self.displayBinCount = displayBinCount
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for `histogram` dashboard widgets backed by `GET /v1/metrics/distribution`.
///
/// Computes client-side quantile estimates (`p50`/`p90`/`p99`) from raw server DDSketch buckets
/// before coalescing dense adaptive buckets into crisp, equal-width display bins while preserving
/// exact sample counts.
public enum HistogramWidgetPresentationBuilder: Sendable {
    /// Maximum number of visual histogram bins rendered on a single value axis.
    public static let maxDisplayBins = 20
    /// Minimum visual bin count when rebinning narrow or multi-series distributions.
    public static let minimumRebinnedCount = 8

    internal struct RankedSeries {
        let series: MetricDistributionSeries
        let displayLabel: String
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<HistogramWidgetPresentation> {
        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        guard case .metricDistribution(let result) = data else {
            return .dataError(
                title: "Incompatible widget data",
                message: "Histogram widget expected metric distribution data."
            )
        }
        return buildFromDistribution(widget: widget, config: config, result: result, locale: locale)
    }

    /// Estimates quantile `quantile` (in `0...1`) from cumulative raw DDSketch bucket counts.
    ///
    /// Aggregates coincident and overlapping non-aligned intervals across multiple series using an
    /// exact piecewise-uniform CDF before interpolating.
    public static func estimateQuantile(
        _ quantile: Double,
        from buckets: [MetricDistributionBucket],
        totalCount: Int64,
        minValue: Double,
        maxValue: Double
    ) -> Double? {
        guard totalCount >= 1, !buckets.isEmpty, minValue.isFinite, maxValue.isFinite, minValue <= maxValue else {
            return nil
        }
        let validBuckets = buckets.filter {
            $0.count >= 1 && $0.lower.isFinite && $0.upper.isFinite && $0.lower <= $0.upper
        }
        let bucketMassTotal = validBuckets.reduce(Int64(0)) { $0 + $1.count }
        guard bucketMassTotal >= 1 else {
            return nil
        }
        let clampedQuantile = min(max(quantile, 0.0), 1.0)
        let targetRank = clampedQuantile * Double(bucketMassTotal)
        return evaluatePiecewiseUniformQuantile(
            targetRank: targetRank,
            buckets: validBuckets,
            minValue: minValue,
            maxValue: maxValue
        )
    }

    private static func buildFromDistribution(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        result: MetricDistributionResult,
        locale: Locale
    ) -> MetricWidgetOutcome<HistogramWidgetPresentation> {
        guard !result.series.isEmpty else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        if let validationError = validateSeries(result.series) {
            return .dataError(
                title: "Invalid distribution data",
                message: validationError
            )
        }

        let ranked = rankSeries(result.series, metricName: result.name, groupBy: config.groupBy, top: config.top)
        let chartUnit = resolveChartUnit(config: config, series: ranked.map(\.series))
        let globalMin = ranked.map(\.series.min).min() ?? 0
        let globalMax = ranked.map(\.series.max).max() ?? globalMin
        guard let totalSamples = sumCounts(ranked.map(\.series.count)) else {
            return .dataError(
                title: "Invalid distribution data",
                message: "Distribution sample counts overflow Int64."
            )
        }
        let context = HistogramRebinContext(
            globalMin: globalMin,
            globalMax: globalMax,
            unit: chartUnit,
            locale: locale
        )
        let presentation = assemblePresentation(
            widget: widget,
            config: config,
            ranked: ranked,
            totalSamples: totalSamples,
            context: context
        )
        return .loaded(presentation)
    }

    private static func assemblePresentation(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        ranked: [RankedSeries],
        totalSamples: Int64,
        context: HistogramRebinContext
    ) -> HistogramWidgetPresentation {
        let displayMode: ObserveDistributionHistogramDisplayMode =
            widget.effectiveHistogramMode == .cdf ? .cdf : .bars
        let rawBuckets = ranked.flatMap(\.series.buckets)
        let displaySeries =
            displayMode == .cdf
            ? buildCDFSeries(ranked: ranked, context: context)
            : buildDisplaySeries(ranked: ranked, context: context)
        let summary = buildSummary(rawBuckets: rawBuckets, totalCount: totalSamples, context: context)
        let chartModel = ObserveDistributionHistogramModel(
            series: displaySeries,
            unit: context.unit,
            valueDomain: context.globalMin...context.globalMax,
            summary: summary,
            threshold: config.thresholdRule,
            displayMode: displayMode
        )
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let accessibilitySummary = ObserveHistogramAccessibilityModel(
            title: title,
            histogram: chartModel,
            locale: context.locale
        ).makeSummary()

        return HistogramWidgetPresentation(
            chartModel: chartModel,
            unit: context.unit,
            totalSampleCount: totalSamples,
            rawBucketCount: rawBuckets.count,
            displayBinCount: chartModel.totalBinCount,
            subtitle: metadataSubtitle(displayMode: displayMode, groupBy: config.groupBy, top: config.top),
            accessibilitySummary: accessibilitySummary
        )
    }

    private static func rankSeries(
        _ series: [MetricDistributionSeries],
        metricName: String,
        groupBy: [String],
        top: Int?
    ) -> [RankedSeries] {
        let sorted =
            series
            .map {
                RankedSeries(series: $0, displayLabel: displayLabel(for: $0, metricName: metricName, groupBy: groupBy))
            }
            .sorted { lhs, rhs in
                if lhs.series.count != rhs.series.count {
                    return lhs.series.count > rhs.series.count
                }
                return lhs.displayLabel != rhs.displayLabel
                    ? lhs.displayLabel < rhs.displayLabel
                    : lhs.series.id < rhs.series.id
            }
        if let top, top > 0 {
            return Array(sorted.prefix(top))
        }
        return sorted
    }

    private static func displayLabel(
        for series: MetricDistributionSeries,
        metricName: String,
        groupBy: [String]
    ) -> String {
        guard !series.labels.isEmpty else {
            return metricName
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

    private static func resolveChartUnit(
        config: MetricWidgetResolvedConfig,
        series: [MetricDistributionSeries]
    ) -> ObserveChartUnit {
        if let widgetUnit = config.widgetUnit {
            return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: widgetUnit, aggregations: [])
        }
        let seriesUnit =
            series
            .compactMap(\.unit)
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: seriesUnit, aggregations: [])
    }

    private static func metadataSubtitle(
        displayMode: ObserveDistributionHistogramDisplayMode,
        groupBy: [String],
        top: Int?
    ) -> String {
        var parts = [displayMode == .cdf ? "cumulative distribution" : "distribution"]
        if !groupBy.isEmpty {
            parts.append("by \(groupBy.joined(separator: ", "))")
        }
        if let top, top > 0 {
            parts.append("top \(top)")
        }
        return parts.joined(separator: " · ")
    }
}

extension HistogramWidgetPresentationBuilder {
    internal static func validateSeries(_ series: [MetricDistributionSeries]) -> String? {
        for item in series {
            guard item.min.isFinite, item.max.isFinite, item.min <= item.max else {
                return "Distribution response contained non-finite or inverted min/max bounds."
            }
            guard item.count >= 1 else {
                return "Distribution series count must be positive."
            }
            guard !item.buckets.isEmpty else {
                return "Distribution series must contain at least one bucket."
            }
            let bucketError = validateBuckets(
                item.buckets,
                seriesMin: item.min,
                seriesMax: item.max,
                expectedCount: item.count
            )
            if let bucketError {
                return bucketError
            }
        }
        return nil
    }

    internal static func validateBuckets(
        _ buckets: [MetricDistributionBucket],
        seriesMin: Double,
        seriesMax: Double,
        expectedCount: Int64
    ) -> String? {
        var bucketCountSum: Int64 = 0
        var previousUpper: Double?
        for bucket in buckets {
            guard bucket.lower.isFinite, bucket.upper.isFinite, bucket.lower <= bucket.upper else {
                return "Distribution response contained non-finite or inverted bucket bounds."
            }
            guard bucket.count >= 1 else {
                return "Distribution bucket count must be positive."
            }
            guard bucket.lower >= seriesMin, bucket.upper <= seriesMax else {
                return "Distribution bucket bounds must lie within series [min, max]."
            }
            if let previousUpper, previousUpper > bucket.lower {
                return "Distribution buckets must be ascending and non-overlapping."
            }
            let (nextSum, overflow) = bucketCountSum.addingReportingOverflow(bucket.count)
            guard !overflow else {
                return "Distribution bucket counts overflow Int64."
            }
            bucketCountSum = nextSum
            previousUpper = bucket.upper
        }
        guard bucketCountSum == expectedCount else {
            return "Distribution bucket counts do not sum to series count."
        }
        return nil
    }

    internal static func sumCounts(_ counts: [Int64]) -> Int64? {
        var total: Int64 = 0
        for count in counts {
            let (next, overflow) = total.addingReportingOverflow(count)
            guard !overflow else { return nil }
            total = next
        }
        return total
    }
}
