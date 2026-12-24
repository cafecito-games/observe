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

    /// Builds per-group cumulative distribution series directly from ordered server distribution
    /// buckets without rebinning or stacking across groups.
    internal static func buildCDFSeries(
        ranked: [RankedSeries],
        context: HistogramRebinContext
    ) -> [ObserveDistributionHistogramSeries] {
        ranked.map { item in
            let bucketCount = item.series.buckets.count
            let totalCount = item.series.count
            var cumulativeCount: Int64 = 0
            let bins = item.series.buckets.enumerated().map { index, bucket in
                cumulativeCount += bucket.count
                let cumulativePercent: Double =
                    index == bucketCount - 1
                    ? 100.0
                    : min(max((Double(cumulativeCount) / Double(totalCount)) * 100.0, 0.0), 100.0)
                return ObserveDistributionHistogramBin(
                    id: "\(item.series.id)-\(index)",
                    lower: bucket.lower,
                    upper: bucket.upper,
                    count: bucket.count,
                    formattedRange: ObserveDistributionHistogramGeometry.formatValueRange(
                        lower: bucket.lower,
                        upper: bucket.upper,
                        unit: context.unit,
                        locale: context.locale
                    ),
                    formattedCount: ObserveDistributionHistogramGeometry.formatSampleCount(
                        bucket.count,
                        locale: context.locale
                    ),
                    cumulativeCount: cumulativeCount,
                    cumulativePercent: cumulativePercent,
                    formattedCumulativeCount: ObserveDistributionHistogramGeometry.formatSampleCount(
                        cumulativeCount,
                        locale: context.locale
                    ),
                    formattedCumulativePercent: ObserveDistributionHistogramGeometry.formatCumulativePercent(
                        cumulativePercent,
                        locale: context.locale
                    )
                )
            }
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
        let boundaryTolerance = targetRank.ulp * 4
        var sweep = QuantileSweepState(intervals: normalized.intervals)

        for index in normalized.coordinates.indices {
            let coord = normalized.coordinates[index]
            sweep.advance(to: coord)

            if let pointCount = normalized.pointCountByCoord[coord], pointCount >= 1 {
                sweep.completedCount += pointCount
                let massAfterPoint = Double(sweep.completedCount) + straddlingMass(at: coord, active: sweep.active)
                if massAfterPoint + boundaryTolerance >= targetRank {
                    return min(max(coord, minValue), maxValue)
                }
            }

            guard index + 1 < normalized.coordinates.count, !sweep.active.isEmpty else {
                continue
            }
            let nextCoord = normalized.coordinates[index + 1]
            let width = nextCoord - coord
            guard width > 0 else {
                continue
            }

            let startMass = Double(sweep.completedCount) + straddlingMass(at: coord, active: sweep.active)
            let endMass = cumulativeMassBeforePoints(
                at: nextCoord,
                completedCount: sweep.completedCount,
                active: sweep.active
            )
            if endMass + boundaryTolerance >= targetRank {
                let intervalMass = endMass - startMass
                let fraction = intervalMass > 0 ? min(max((targetRank - startMass) / intervalMass, 0.0), 1.0) : 0.0
                return min(max(coord + fraction * width, minValue), maxValue)
            }
        }
        return maxValue
    }

    private struct QuantileSweepState {
        let intervals: [MetricDistributionBucket]
        var active: [MetricDistributionBucket] = []
        var nextIndex = 0
        var completedCount: Int64 = 0

        mutating func advance(to coord: Double) {
            active.removeAll { bucket in
                if bucket.upper <= coord {
                    completedCount += bucket.count
                    return true
                }
                return false
            }
            while nextIndex < intervals.count {
                let candidate = intervals[nextIndex]
                guard candidate.lower <= coord else {
                    break
                }
                if candidate.upper > coord {
                    active.append(candidate)
                } else {
                    completedCount += candidate.count
                }
                nextIndex += 1
            }
        }
    }

    private struct DecomposedDistributionBuckets {
        let coordinates: [Double]
        let intervals: [MetricDistributionBucket]
        let pointCountByCoord: [Double: Int64]
    }

    private static func straddlingMass(at coord: Double, active: [MetricDistributionBucket]) -> Double {
        active.reduce(0.0) { partial, bucket in
            guard bucket.lower < coord, coord < bucket.upper else {
                return partial
            }
            return partial + Double(bucket.count) * ((coord - bucket.lower) / (bucket.upper - bucket.lower))
        }
    }

    private static func cumulativeMassBeforePoints(
        at coord: Double,
        completedCount: Int64,
        active: [MetricDistributionBucket]
    ) -> Double {
        var exactCount = completedCount
        var fractionalMass = 0.0
        for bucket in active {
            if bucket.upper <= coord {
                exactCount += bucket.count
            } else if bucket.lower < coord {
                fractionalMass += Double(bucket.count) * ((coord - bucket.lower) / (bucket.upper - bucket.lower))
            }
        }
        return Double(exactCount) + fractionalMass
    }

    private static func decomposeDistributionBuckets(
        _ buckets: [MetricDistributionBucket]
    ) -> DecomposedDistributionBuckets {
        var coordinateSet: Set<Double> = []
        var pointCountByCoord: [Double: Int64] = [:]
        var intervals: [MetricDistributionBucket] = []
        intervals.reserveCapacity(buckets.count)

        for bucket in buckets {
            let lower = bucket.lower == 0 ? 0.0 : bucket.lower
            let upper = bucket.upper == 0 ? 0.0 : bucket.upper
            coordinateSet.insert(lower)
            coordinateSet.insert(upper)
            if lower == upper {
                pointCountByCoord[lower, default: 0] += bucket.count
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
            pointCountByCoord: pointCountByCoord
        )
    }
}
