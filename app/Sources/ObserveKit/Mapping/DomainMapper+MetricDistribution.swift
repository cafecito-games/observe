// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Metric Distribution Wire Encoding

    internal static func makeMetricDistributionQueryInput(
        _ query: MetricDistributionQuery,
        now: Date
    ) throws -> Operations.getMetricDistribution.Input.Query {
        let trimmedName = query.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "metric name is required")
        }
        if let top = query.top, top < 0 {
            throw ObserveError.badRequest(statusCode: 400, message: "'top' must be non-negative")
        }
        let encodedStep = try encodeDistributionStep(query.step)
        try validateMetricFilterKeys(query.whereFilters, fieldPrefix: "where")
        try validateMetricGroupByDimensions(query.groupBy, fieldPrefix: "group_by")

        let resolvedWindow = query.timeRange.queryParameters(now: now)
        let wherePairs: [String]? =
            query.whereFilters.isEmpty
            ? nil
            : query.whereFilters.keys.sorted().map { key in
                "\(key)=\(query.whereFilters[key] ?? "")"
            }

        return Operations.getMetricDistribution.Input.Query(
            step: encodedStep,
            project: optionalNonEmpty(query.project),
            name: trimmedName,
            from: resolvedWindow.from,
            to: resolvedWindow.to,
            _where: wherePairs,
            group_by: query.groupBy.isEmpty ? nil : query.groupBy,
            top: query.top.map(Int64.init)
        )
    }

    private static func encodeDistributionStep(_ step: TimeInterval?) throws -> String? {
        guard let step else {
            return nil
        }
        guard step.isFinite,
            let wholeSeconds = Int64(exactly: step),
            wholeSeconds >= 10,
            wholeSeconds % 10 == 0
        else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "step must be a positive duration divisible by 10s"
            )
        }
        return TimeRange.formatGoDuration(step)
    }

    // MARK: - Metric Distribution Response Mapping

    internal static func mapMetricDistributionSeriesType(
        _ dto: Components.Schemas.MetricDistributionSeries._typePayload
    ) -> MetricType {
        switch dto {
        case .counter:
            return .counter
        case .gauge:
            return .gauge
        case .distribution:
            return .distribution
        }
    }

    internal static func mapMetricDistributionResult(
        _ dto: Components.Schemas.MetricDistributionResult
    ) throws -> MetricDistributionResult {
        let name = try requireNonEmpty(dto.name, typeName: "MetricDistributionResult", field: "name")
        guard dto.to >= dto.from else {
            throw MappingError(
                typeName: "MetricDistributionResult",
                field: "to",
                reason: "end timestamp must not precede start timestamp"
            )
        }

        guard let stepSeconds = dto.step_seconds else {
            return try mapWholeWindowDistributionResult(dto, name: name)
        }
        return try mapTimeSlicedDistributionResult(dto, name: name, stepSeconds: stepSeconds)
    }

    internal static func mapMetricDistributionSeries(
        _ dto: Components.Schemas.MetricDistributionSeries,
        slices: [MetricDistributionSlice]? = nil
    ) throws -> MetricDistributionSeries {
        let count = try requirePositive(dto.count, typeName: "MetricDistributionSeries", field: "count")
        let minValue = try requireFinite(dto.min, typeName: "MetricDistributionSeries", field: "min")
        let maxValue = try requireFinite(dto.max, typeName: "MetricDistributionSeries", field: "max")
        guard minValue <= maxValue else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "max",
                reason: "max (\(maxValue)) must not be less than min (\(minValue))"
            )
        }
        let relativeAccuracy = try requireFinite(
            dto.relative_accuracy,
            typeName: "MetricDistributionSeries",
            field: "relative_accuracy"
        )
        guard relativeAccuracy > 0 else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "relative_accuracy",
                reason: "must be positive (got \(relativeAccuracy))"
            )
        }
        guard !dto.buckets.isEmpty else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "buckets",
                reason: "buckets must not be empty"
            )
        }

        let buckets = try mapMetricDistributionBuckets(
            dto.buckets,
            seriesMin: minValue,
            seriesMax: maxValue,
            expectedCount: count
        )
        let quartiles = try mapDistributionQuartiles(dto)

        return MetricDistributionSeries(
            type: mapMetricDistributionSeriesType(dto._type),
            unit: optionalNonEmpty(dto.unit),
            labels: dto.labels?.additionalProperties ?? [:],
            count: count,
            min: minValue,
            max: maxValue,
            relativeAccuracy: relativeAccuracy,
            buckets: buckets,
            p25: quartiles.p25,
            p50: quartiles.p50,
            p75: quartiles.p75,
            slices: slices
        )
    }

    private struct MappedQuartiles {
        let p25: Double?
        let p50: Double?
        let p75: Double?
    }

    private static func mapDistributionQuartiles(
        _ dto: Components.Schemas.MetricDistributionSeries
    ) throws -> MappedQuartiles {
        let p25 = try dto.p25.map { try requireFinite($0, typeName: "MetricDistributionSeries", field: "p25") }
        let p50 = try dto.p50.map { try requireFinite($0, typeName: "MetricDistributionSeries", field: "p50") }
        let p75 = try dto.p75.map { try requireFinite($0, typeName: "MetricDistributionSeries", field: "p75") }
        return MappedQuartiles(p25: p25, p50: p50, p75: p75)
    }

    private static func mapMetricDistributionBuckets(
        _ rawBuckets: [Components.Schemas.MetricDistributionBucket],
        seriesMin: Double,
        seriesMax: Double,
        expectedCount: Int64
    ) throws -> [MetricDistributionBucket] {
        var mappedBuckets: [MetricDistributionBucket] = []
        mappedBuckets.reserveCapacity(rawBuckets.count)
        var bucketCountSum: Int64 = 0
        var previousUpper: Double?

        for bucketDTO in rawBuckets {
            let bucket = try mapMetricDistributionBucket(
                bucketDTO,
                seriesMin: seriesMin,
                seriesMax: seriesMax,
                previousUpper: previousUpper
            )
            let (nextSum, overflow) = bucketCountSum.addingReportingOverflow(bucket.count)
            guard !overflow else {
                throw MappingError(
                    typeName: "MetricDistributionSeries",
                    field: "buckets",
                    reason: "bucket count sum overflows Int64"
                )
            }
            bucketCountSum = nextSum
            previousUpper = bucket.upper
            mappedBuckets.append(bucket)
        }

        guard bucketCountSum == expectedCount else {
            throw MappingError(
                typeName: "MetricDistributionSeries",
                field: "count",
                reason: "sum of bucket counts (\(bucketCountSum)) does not match series count (\(expectedCount))"
            )
        }
        return mappedBuckets
    }

    private static func mapMetricDistributionBucket(
        _ dto: Components.Schemas.MetricDistributionBucket,
        seriesMin: Double,
        seriesMax: Double,
        previousUpper: Double?
    ) throws -> MetricDistributionBucket {
        let lower = try requireFinite(dto.lower, typeName: "MetricDistributionBucket", field: "lower")
        let upper = try requireFinite(dto.upper, typeName: "MetricDistributionBucket", field: "upper")
        guard lower <= upper else {
            throw MappingError(
                typeName: "MetricDistributionBucket",
                field: "upper",
                reason: "upper bound (\(upper)) must not be less than lower bound (\(lower))"
            )
        }
        guard lower >= seriesMin else {
            throw MappingError(
                typeName: "MetricDistributionBucket",
                field: "lower",
                reason: "bucket lower bound (\(lower)) precedes series min (\(seriesMin))"
            )
        }
        guard upper <= seriesMax else {
            throw MappingError(
                typeName: "MetricDistributionBucket",
                field: "upper",
                reason: "bucket upper bound (\(upper)) exceeds series max (\(seriesMax))"
            )
        }
        if let previousUpper, previousUpper > lower {
            throw MappingError(
                typeName: "MetricDistributionBucket",
                field: "lower",
                reason: "bucket lower bound (\(lower)) overlaps previous upper bound (\(previousUpper))"
            )
        }
        let bucketCount = try requirePositive(dto.count, typeName: "MetricDistributionBucket", field: "count")
        return MetricDistributionBucket(lower: lower, upper: upper, count: bucketCount)
    }

    // MARK: - Shared Metric Filter Validation

    internal static func validateMetricFilterKeys(_ filters: [String: String], fieldPrefix: String) throws {
        for key in filters.keys {
            let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, trimmed == key else {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "\(fieldPrefix) filter key '\(key)' must be non-empty without surrounding whitespace"
                )
            }
        }
    }

    internal static func validateMetricGroupByDimensions(_ dimensions: [String], fieldPrefix: String) throws {
        for dimension in dimensions {
            let trimmed = dimension.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, trimmed == dimension else {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "\(fieldPrefix) dimension '\(dimension)' must be non-empty without surrounding whitespace"
                )
            }
        }
    }
}
