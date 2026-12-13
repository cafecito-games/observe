// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    internal static func mapWholeWindowDistributionResult(
        _ dto: Components.Schemas.MetricDistributionResult,
        name: String
    ) throws -> MetricDistributionResult {
        if dto.boundaries != nil {
            throw MappingError(
                typeName: "MetricDistributionResult",
                field: "boundaries",
                reason: "boundaries must be omitted when step_seconds is absent"
            )
        }
        for seriesDTO in dto.series where seriesDTO.slices != nil {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "slices",
                reason: "slices must be omitted when step_seconds is absent"
            )
        }
        return MetricDistributionResult(
            name: name,
            from: dto.from,
            to: dto.to,
            stepSeconds: nil,
            boundaries: nil,
            series: try dto.series.map { try mapMetricDistributionSeries($0, slices: nil) }
        )
    }

    internal static func mapTimeSlicedDistributionResult(
        _ dto: Components.Schemas.MetricDistributionResult,
        name: String,
        stepSeconds: Int64
    ) throws -> MetricDistributionResult {
        guard stepSeconds >= 10, stepSeconds % 10 == 0 else {
            throw MappingError(
                typeName: "MetricDistributionResult",
                field: "step_seconds",
                reason: "must be at least 10 and divisible by 10 (got \(stepSeconds))"
            )
        }
        if dto.series.isEmpty {
            if let boundaries = dto.boundaries, !boundaries.isEmpty {
                throw MappingError(
                    typeName: "MetricDistributionResult",
                    field: "boundaries",
                    reason: "boundaries must be absent or empty when series is empty"
                )
            }
            return MetricDistributionResult(
                name: name,
                from: dto.from,
                to: dto.to,
                stepSeconds: stepSeconds,
                boundaries: nil,
                series: []
            )
        }

        let boundaries = try validateDistributionBoundaries(dto.boundaries)
        let mappedSeries = try mapSlicedSeriesList(
            dto.series,
            stepSeconds: stepSeconds,
            expectedBinCount: boundaries.count - 1
        )
        return MetricDistributionResult(
            name: name,
            from: dto.from,
            to: dto.to,
            stepSeconds: stepSeconds,
            boundaries: boundaries,
            series: mappedSeries
        )
    }

    private static func mapSlicedSeriesList(
        _ rawSeries: [Components.Schemas.MetricDistributionSeries],
        stepSeconds: Int64,
        expectedBinCount: Int
    ) throws -> [MetricDistributionSeries] {
        var referenceTimestamps: [Date]?
        var mappedSeries: [MetricDistributionSeries] = []
        mappedSeries.reserveCapacity(rawSeries.count)

        for seriesDTO in rawSeries {
            let baseSeries = try mapMetricDistributionSeries(seriesDTO, slices: nil)
            let slices = try mapMetricDistributionSlices(
                seriesDTO.slices,
                stepSeconds: stepSeconds,
                expectedBinCount: expectedBinCount,
                expectedSeriesCount: baseSeries.count,
                referenceTimestamps: &referenceTimestamps
            )
            mappedSeries.append(
                MetricDistributionSeries(
                    type: baseSeries.type,
                    unit: baseSeries.unit,
                    labels: baseSeries.labels,
                    count: baseSeries.count,
                    min: baseSeries.min,
                    max: baseSeries.max,
                    relativeAccuracy: baseSeries.relativeAccuracy,
                    buckets: baseSeries.buckets,
                    slices: slices
                )
            )
        }
        return mappedSeries
    }

    private static func validateDistributionBoundaries(_ rawBoundaries: [Double]?) throws -> [Double] {
        guard let boundaries = rawBoundaries, boundaries.count >= 2 else {
            throw MappingError(
                typeName: "MetricDistributionResult",
                field: "boundaries",
                reason: "must contain at least 2 boundary values when series is non-empty"
            )
        }
        var previous: Double?
        for boundary in boundaries {
            let finiteBoundary = try requireFinite(
                boundary,
                typeName: "MetricDistributionResult",
                field: "boundaries"
            )
            if let previous, !(previous < finiteBoundary) {
                throw MappingError(
                    typeName: "MetricDistributionResult",
                    field: "boundaries",
                    reason: "boundaries must be strictly increasing (\(previous) is not less than \(finiteBoundary))"
                )
            }
            previous = finiteBoundary
        }
        return boundaries
    }

    private static func mapMetricDistributionSlices(
        _ rawSlices: [Components.Schemas.MetricDistributionSlice]?,
        stepSeconds: Int64,
        expectedBinCount: Int,
        expectedSeriesCount: Int64,
        referenceTimestamps: inout [Date]?
    ) throws -> [MetricDistributionSlice] {
        guard let rawSlices, !rawSlices.isEmpty else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "slices",
                reason: "slices must be non-empty when step_seconds is present"
            )
        }

        var mappedSlices: [MetricDistributionSlice] = []
        mappedSlices.reserveCapacity(rawSlices.count)
        var previousEpochSeconds: Int64?
        var seriesSliceCountSum: Int64 = 0

        for sliceDTO in rawSlices {
            let mapped = try mapMetricDistributionSlice(
                sliceDTO,
                stepSeconds: stepSeconds,
                expectedBinCount: expectedBinCount,
                previousEpochSeconds: &previousEpochSeconds
            )
            let (nextTotal, overflow) = seriesSliceCountSum.addingReportingOverflow(mapped.count)
            guard !overflow else {
                throw MappingError(
                    typeName: "MetricDistributionSeries",
                    field: "slices",
                    reason: "slice count sum overflows Int64"
                )
            }
            seriesSliceCountSum = nextTotal
            mappedSlices.append(mapped)
        }

        guard seriesSliceCountSum == expectedSeriesCount else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "slices",
                reason:
                    "sum of slice counts (\(seriesSliceCountSum)) does not match series count (\(expectedSeriesCount))"
            )
        }

        let timestamps = mappedSlices.map(\.start)
        if let expectedTimestamps = referenceTimestamps {
            guard timestamps == expectedTimestamps else {
                throw MappingError(
                    typeName: "MetricDistributionSeries",
                    field: "slices",
                    reason: "all series must share identical slice start timestamps"
                )
            }
        } else {
            referenceTimestamps = timestamps
        }
        return mappedSlices
    }

    private static func mapMetricDistributionSlice(
        _ dto: Components.Schemas.MetricDistributionSlice,
        stepSeconds: Int64,
        expectedBinCount: Int,
        previousEpochSeconds: inout Int64?
    ) throws -> MetricDistributionSlice {
        guard dto.count >= Int64.zero else {
            throw MappingError(
                typeName: "MetricDistributionSlice",
                field: "count",
                reason: "must be non-negative (got \(dto.count))"
            )
        }
        let rawEpoch = dto.start.timeIntervalSince1970
        guard rawEpoch.isFinite,
            let epochSeconds = Int64(exactly: rawEpoch),
            epochSeconds % stepSeconds == 0
        else {
            throw MappingError(
                typeName: "MetricDistributionSlice",
                field: "start",
                reason: "slice start must be aligned to a multiple of \(stepSeconds)s since Unix epoch"
            )
        }
        if let previous = previousEpochSeconds {
            let (expectedNext, overflow) = previous.addingReportingOverflow(stepSeconds)
            guard !overflow, epochSeconds == expectedNext else {
                throw MappingError(
                    typeName: "MetricDistributionSlice",
                    field: "start",
                    reason: "consecutive slices must advance by exactly \(stepSeconds)s"
                )
            }
        }
        previousEpochSeconds = epochSeconds

        if dto.count == Int64.zero {
            guard dto.counts == nil else {
                throw MappingError(
                    typeName: "MetricDistributionSlice",
                    field: "counts",
                    reason: "counts must be omitted on missing slices where count is 0"
                )
            }
            return MetricDistributionSlice(start: dto.start, count: 0, counts: nil)
        }

        let counts = try validateSliceCounts(
            dto.counts,
            expectedBinCount: expectedBinCount,
            expectedSliceCount: dto.count
        )
        return MetricDistributionSlice(start: dto.start, count: dto.count, counts: counts)
    }

    private static func validateSliceCounts(
        _ rawCounts: [Int64]?,
        expectedBinCount: Int,
        expectedSliceCount: Int64
    ) throws -> [Int64] {
        guard let counts = rawCounts else {
            throw MappingError(
                typeName: "MetricDistributionSlice",
                field: "counts",
                reason: "counts must be present when slice count is positive"
            )
        }
        guard counts.count == expectedBinCount else {
            throw MappingError(
                typeName: "MetricDistributionSlice",
                field: "counts",
                reason: "counts length (\(counts.count)) must equal boundaries.count - 1 (\(expectedBinCount))"
            )
        }
        var sum: Int64 = 0
        for value in counts {
            guard value >= 0 else {
                throw MappingError(
                    typeName: "MetricDistributionSlice",
                    field: "counts",
                    reason: "bin count must be non-negative (got \(value))"
                )
            }
            let (nextSum, overflow) = sum.addingReportingOverflow(value)
            guard !overflow else {
                throw MappingError(
                    typeName: "MetricDistributionSlice",
                    field: "counts",
                    reason: "slice bin count sum overflows Int64"
                )
            }
            sum = nextSum
        }
        guard sum == expectedSliceCount else {
            throw MappingError(
                typeName: "MetricDistributionSlice",
                field: "count",
                reason: "sum of slice counts (\(sum)) does not match slice count (\(expectedSliceCount))"
            )
        }
        return counts
    }
}
