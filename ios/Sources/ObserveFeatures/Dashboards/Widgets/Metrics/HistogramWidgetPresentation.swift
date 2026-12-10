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
        let clampedQuantile = min(max(quantile, 0.0), 1.0)
        let sorted = buckets.sorted { lhs, rhs in
            let lhsMid = (lhs.lower + lhs.upper) * 0.5
            let rhsMid = (rhs.lower + rhs.upper) * 0.5
            if lhsMid != rhsMid {
                return lhsMid < rhsMid
            }
            return lhs.lower != rhs.lower ? lhs.lower < rhs.lower : lhs.upper < rhs.upper
        }

        let target = clampedQuantile * Double(totalCount)
        var cumulative: Int64 = 0
        for bucket in sorted where bucket.count >= 1 && bucket.lower.isFinite && bucket.upper.isFinite {
            let nextCumulative = cumulative + bucket.count
            if Double(nextCumulative) >= target {
                let fraction = min(max((target - Double(cumulative)) / Double(bucket.count), 0.0), 1.0)
                let rawEstimate = bucket.lower + fraction * max(bucket.upper - bucket.lower, 0)
                return min(max(rawEstimate, minValue), maxValue)
            }
            cumulative = nextCumulative
        }
        return maxValue
    }

    private static func buildFromDistribution(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        result: MetricDistributionResult,
        locale: Locale
    ) -> MetricWidgetOutcome<HistogramWidgetPresentation> {
        let nonEmptySeries = result.series.filter { !$0.buckets.isEmpty && $0.count >= 1 }
        guard !nonEmptySeries.isEmpty else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        guard allSeriesValid(nonEmptySeries) else {
            return .dataError(
                title: "Invalid distribution data",
                message: "Distribution response contained non-finite or invalid bucket bounds."
            )
        }

        let ranked = rankSeries(nonEmptySeries, metricName: result.name, groupBy: config.groupBy, top: config.top)
        let chartUnit = resolveChartUnit(config: config, series: ranked.map(\.series))
        let globalMin = ranked.map(\.series.min).min() ?? 0
        let globalMax = ranked.map(\.series.max).max() ?? globalMin
        let totalSamples = ranked.reduce(Int64(0)) { $0 + $1.series.count }
        let rawBuckets = ranked.flatMap(\.series.buckets)

        let context = HistogramRebinContext(
            globalMin: globalMin,
            globalMax: globalMax,
            unit: chartUnit,
            locale: locale
        )
        let displaySeries = buildDisplaySeries(ranked: ranked, context: context)
        let summary = buildSummary(rawBuckets: rawBuckets, totalCount: totalSamples, context: context)
        let chartModel = ObserveDistributionHistogramModel(
            series: displaySeries,
            unit: chartUnit,
            valueDomain: globalMin...globalMax,
            summary: summary,
            threshold: config.thresholdRule
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let accessibilitySummary = ObserveHistogramAccessibilityModel(
            title: title,
            histogram: chartModel,
            locale: locale
        ).makeSummary()

        return .loaded(
            HistogramWidgetPresentation(
                chartModel: chartModel,
                unit: chartUnit,
                totalSampleCount: totalSamples,
                rawBucketCount: rawBuckets.count,
                displayBinCount: chartModel.totalBinCount,
                subtitle: metadataSubtitle(groupBy: config.groupBy, top: config.top),
                accessibilitySummary: accessibilitySummary
            )
        )
    }

    private static func allSeriesValid(_ series: [MetricDistributionSeries]) -> Bool {
        for item in series {
            guard item.min.isFinite, item.max.isFinite, item.min <= item.max, item.count >= 1 else {
                return false
            }
            for bucket in item.buckets {
                guard bucket.lower.isFinite, bucket.upper.isFinite, bucket.lower <= bucket.upper, bucket.count >= 1
                else {
                    return false
                }
            }
        }
        return true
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

    private static func metadataSubtitle(groupBy: [String], top: Int?) -> String {
        var parts = ["distribution"]
        if !groupBy.isEmpty {
            parts.append("by \(groupBy.joined(separator: ", "))")
        }
        if let top, top > 0 {
            parts.append("top \(top)")
        }
        return parts.joined(separator: " · ")
    }
}
