// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

internal struct HistogramRebinContext: Sendable {
    let globalMin: Double
    let globalMax: Double
    let unit: ObserveChartUnit
    let locale: Locale

    var span: Double {
        globalMax - globalMin
    }
}

extension HistogramWidgetPresentationBuilder {
    internal static func buildDisplaySeries(
        ranked: [RankedSeries],
        context: HistogramRebinContext
    ) -> [ObserveDistributionHistogramSeries] {
        if context.span <= 0 {
            return buildDegenerateSeries(ranked: ranked, context: context)
        }
        if ranked.count == 1, let only = ranked.first {
            if shouldPreserveRawBuckets(only.series.buckets, span: context.span) {
                return [buildPreservedSeries(only, context: context)]
            }
        }

        let rawCount = ranked.reduce(0) { $0 + $1.series.buckets.count }
        let binCount = min(max(rawCount, minimumRebinnedCount), maxDisplayBins)
        return ranked.map { item in
            let bins = rebinSeries(item.series, binCount: binCount, context: context)
            return ObserveDistributionHistogramSeries(
                id: item.series.id,
                name: item.displayLabel,
                totalCount: item.series.count,
                minValue: item.series.min,
                maxValue: item.series.max,
                bins: bins
            )
        }
    }

    internal static func buildSummary(
        rawBuckets: [MetricDistributionBucket],
        totalCount: Int64,
        context: HistogramRebinContext
    ) -> ObserveDistributionHistogramSummary {
        let estimate: (Double) -> Double? = { quantile in
            guard context.span > 0 else {
                return nil
            }
            return estimateQuantile(
                quantile,
                from: rawBuckets,
                totalCount: totalCount,
                minValue: context.globalMin,
                maxValue: context.globalMax
            )
        }
        let p50 = estimate(0.50)
        let p90 = estimate(0.90)
        let p99 = estimate(0.99)
        let format: (Double) -> String = { value in
            ObserveChartValueFormatter.formatValue(value, unit: context.unit, locale: context.locale)
        }

        return ObserveDistributionHistogramSummary(
            totalCount: totalCount,
            formattedTotalCount: ObserveDistributionHistogramGeometry.formatSampleCount(
                totalCount,
                locale: context.locale
            ),
            minValue: context.globalMin,
            maxValue: context.globalMax,
            formattedMin: format(context.globalMin),
            formattedMax: format(context.globalMax),
            p50: p50,
            p90: p90,
            p99: p99,
            formattedP50: p50.map(format),
            formattedP90: p90.map(format),
            formattedP99: p99.map(format)
        )
    }

    private static func buildDegenerateSeries(
        ranked: [RankedSeries],
        context: HistogramRebinContext
    ) -> [ObserveDistributionHistogramSeries] {
        ranked.map { item in
            let bin = makeBin(
                id: "\(item.series.id)-0",
                range: context.globalMin...context.globalMin,
                count: item.series.count,
                context: context
            )
            return ObserveDistributionHistogramSeries(
                id: item.series.id,
                name: item.displayLabel,
                totalCount: item.series.count,
                minValue: item.series.min,
                maxValue: item.series.max,
                bins: [bin]
            )
        }
    }

    private static func buildPreservedSeries(
        _ ranked: RankedSeries,
        context: HistogramRebinContext
    ) -> ObserveDistributionHistogramSeries {
        let bins = ranked.series.buckets.enumerated().map { index, bucket in
            makeBin(
                id: "\(ranked.series.id)-\(index)",
                range: bucket.lower...bucket.upper,
                count: bucket.count,
                context: context
            )
        }
        return ObserveDistributionHistogramSeries(
            id: ranked.series.id,
            name: ranked.displayLabel,
            totalCount: ranked.series.count,
            minValue: ranked.series.min,
            maxValue: ranked.series.max,
            bins: bins
        )
    }

    private static func shouldPreserveRawBuckets(_ buckets: [MetricDistributionBucket], span: Double) -> Bool {
        guard buckets.count <= maxDisplayBins, span > 0 else {
            return false
        }
        let minVisibleWidth = span * 0.015
        return buckets.allSatisfy { ($0.upper - $0.lower) >= minVisibleWidth }
    }

    private static func rebinSeries(
        _ series: MetricDistributionSeries,
        binCount: Int,
        context: HistogramRebinContext
    ) -> [ObserveDistributionHistogramBin] {
        let width = context.span / Double(binCount)
        var counts = Array(repeating: Int64(0), count: binCount)
        for bucket in series.buckets {
            let midpoint = (bucket.lower + bucket.upper) * 0.5
            let rawIndex = Int(floor((midpoint - context.globalMin) / width))
            let index = min(max(rawIndex, 0), binCount - 1)
            counts[index] += bucket.count
        }

        var bins: [ObserveDistributionHistogramBin] = []
        bins.reserveCapacity(binCount)
        for index in 0..<binCount where counts[index] >= 1 {
            let lower = context.globalMin + Double(index) * width
            let upper = index == binCount - 1 ? context.globalMax : context.globalMin + Double(index + 1) * width
            bins.append(
                makeBin(
                    id: "\(series.id)-\(index)",
                    range: lower...upper,
                    count: counts[index],
                    context: context
                )
            )
        }
        return bins
    }

    private static func makeBin(
        id: String,
        range: ClosedRange<Double>,
        count: Int64,
        context: HistogramRebinContext
    ) -> ObserveDistributionHistogramBin {
        ObserveDistributionHistogramBin(
            id: id,
            lower: range.lowerBound,
            upper: range.upperBound,
            count: count,
            formattedRange: ObserveDistributionHistogramGeometry.formatValueRange(
                lower: range.lowerBound,
                upper: range.upperBound,
                unit: context.unit,
                locale: context.locale
            ),
            formattedCount: ObserveDistributionHistogramGeometry.formatSampleCount(count, locale: context.locale)
        )
    }

    internal static func evaluatePiecewiseUniformQuantile(
        targetRank: Double,
        buckets: [MetricDistributionBucket],
        minValue: Double,
        maxValue: Double
    ) -> Double {
        let normalized = decomposeDistributionBuckets(buckets)
        var activeIntervals: [MetricDistributionBucket] = []
        var nextIntervalIndex = 0
        var cumulative = 0.0

        for index in normalized.coordinates.indices {
            let coord = normalized.coordinates[index]
            activeIntervals.removeAll { $0.upper <= coord }
            while nextIntervalIndex < normalized.intervals.count {
                let candidate = normalized.intervals[nextIntervalIndex]
                guard candidate.lower <= coord else {
                    break
                }
                if candidate.upper > coord {
                    activeIntervals.append(candidate)
                }
                nextIntervalIndex += 1
            }

            if let pointMass = normalized.pointMassByCoord[coord], pointMass > 0 {
                if cumulative + pointMass >= targetRank {
                    return min(max(coord, minValue), maxValue)
                }
                cumulative += pointMass
            }

            guard index + 1 < normalized.coordinates.count else {
                continue
            }
            let nextCoord = normalized.coordinates[index + 1]
            let width = nextCoord - coord
            guard width > 0, !activeIntervals.isEmpty else {
                continue
            }

            let intervalMass = activeIntervals.reduce(0.0) { partial, bucket in
                partial + Double(bucket.count) * (width / (bucket.upper - bucket.lower))
            }
            if intervalMass > 0, cumulative + intervalMass >= targetRank {
                let fraction = min(max((targetRank - cumulative) / intervalMass, 0.0), 1.0)
                return min(max(coord + fraction * width, minValue), maxValue)
            }
            cumulative += intervalMass
        }
        return maxValue
    }

    private struct DecomposedDistributionBuckets {
        let coordinates: [Double]
        let intervals: [MetricDistributionBucket]
        let pointMassByCoord: [Double: Double]
    }

    private static func decomposeDistributionBuckets(
        _ buckets: [MetricDistributionBucket]
    ) -> DecomposedDistributionBuckets {
        var coordinateSet: Set<Double> = []
        var pointMassByCoord: [Double: Double] = [:]
        var intervals: [MetricDistributionBucket] = []
        intervals.reserveCapacity(buckets.count)

        for bucket in buckets {
            let lower = bucket.lower == 0 ? 0.0 : bucket.lower
            let upper = bucket.upper == 0 ? 0.0 : bucket.upper
            coordinateSet.insert(lower)
            coordinateSet.insert(upper)
            if lower == upper {
                pointMassByCoord[lower, default: 0] += Double(bucket.count)
            } else {
                intervals.append(MetricDistributionBucket(lower: lower, upper: upper, count: bucket.count))
            }
        }

        intervals.sort { lhs, rhs in
            lhs.lower != rhs.lower ? lhs.lower < rhs.lower : lhs.upper < rhs.upper
        }
        return DecomposedDistributionBuckets(
            coordinates: coordinateSet.sorted(),
            intervals: intervals,
            pointMassByCoord: pointMassByCoord
        )
    }
}
