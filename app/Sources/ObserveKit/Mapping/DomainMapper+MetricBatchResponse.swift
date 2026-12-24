// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Batch Metrics Response Mapping

    internal static func mapBatchMetricsResult(
        _ dto: Components.Schemas.BatchMetricsResult
    ) throws -> BatchMetricsResult {
        guard dto.to >= dto.from else {
            throw MappingError(
                typeName: "BatchMetricsResult",
                field: "to",
                reason: "end timestamp must not precede start timestamp"
            )
        }
        let stepNanoseconds = try requirePositive(dto.step, typeName: "BatchMetricsResult", field: "step")

        var seenFormulaNames: Set<String> = []
        var mappedFormulas: [BatchFormulaResult] = []
        mappedFormulas.reserveCapacity(dto.formulas.count)
        for formulaDTO in dto.formulas {
            let mapped = try mapBatchFormulaResult(formulaDTO)
            guard seenFormulaNames.insert(mapped.name).inserted else {
                throw MappingError(
                    typeName: "BatchMetricsResult",
                    field: "formulas",
                    reason: "duplicate formula name '\(mapped.name)'"
                )
            }
            mappedFormulas.append(mapped)
        }

        let mappedQueries = try dto.queries.map(mapBatchQueryResults)
        return BatchMetricsResult(
            from: dto.from,
            to: dto.to,
            step: Double(stepNanoseconds) / 1_000_000_000,
            formulas: mappedFormulas,
            queries: mappedQueries
        )
    }

    private static func mapBatchQueryResults(
        _ rawQueries: [Components.Schemas.BatchQueryResult]
    ) throws -> [BatchQueryResult] {
        var seenQueryNames: Set<String> = []
        var resolvedQueries: [BatchQueryResult] = []
        resolvedQueries.reserveCapacity(rawQueries.count)
        for queryDTO in rawQueries {
            let mapped = try mapBatchQueryResult(queryDTO)
            guard seenQueryNames.insert(mapped.name).inserted else {
                throw MappingError(
                    typeName: "BatchMetricsResult",
                    field: "queries",
                    reason: "duplicate query name '\(mapped.name)'"
                )
            }
            resolvedQueries.append(mapped)
        }
        return resolvedQueries
    }

    internal static func mapBatchFormulaResult(
        _ dto: Components.Schemas.BatchFormulaResult
    ) throws -> BatchFormulaResult {
        let name = try requireNonEmpty(dto.name, typeName: "BatchFormulaResult", field: "name")
        let output: BatchMetricOutput = dto.output == .scalar ? .scalar : .series

        guard (dto.previous_from == nil) == (dto.previous_to == nil) else {
            throw MappingError(
                typeName: "BatchFormulaResult",
                field: "previous_from",
                reason: "previous comparison bounds must both be present or both be omitted"
            )
        }
        if let previousFrom = dto.previous_from, let previousTo = dto.previous_to, previousTo < previousFrom {
            throw MappingError(
                typeName: "BatchFormulaResult",
                field: "previous_to",
                reason: "previous comparison end timestamp must not precede start timestamp"
            )
        }

        let series = try dto.series.map(mapBatchMetricSeries)
        return BatchFormulaResult(
            name: name,
            output: output,
            series: series,
            previousFrom: dto.previous_from,
            previousTo: dto.previous_to
        )
    }

    internal static func mapBatchQueryResult(
        _ dto: Components.Schemas.BatchQueryResult
    ) throws -> BatchQueryResult {
        let name = try requireNonEmpty(dto.name, typeName: "BatchQueryResult", field: "name")
        let series = try dto.series.map(mapBatchMetricSeries)
        return BatchQueryResult(name: name, series: series)
    }

    internal static func mapBatchMetricSeries(
        _ dto: Components.Schemas.BatchMetricSeries
    ) throws -> BatchMetricSeries {
        let points = try (dto.points ?? []).map(mapBatchMetricPoint)
        let value = try optionalFinite(dto.value, typeName: "BatchMetricSeries", field: "value")
        let previousValue = try optionalFinite(
            dto.previous_value,
            typeName: "BatchMetricSeries",
            field: "previous_value"
        )
        return BatchMetricSeries(
            labels: dto.labels?.additionalProperties ?? [:],
            points: points,
            value: value,
            previousValue: previousValue
        )
    }

    internal static func mapBatchMetricPoint(
        _ dto: Components.Schemas.BatchMetricPoint
    ) throws -> BatchMetricPoint {
        BatchMetricPoint(
            timestamp: dto.timestamp,
            value: try optionalFinite(dto.value, typeName: "BatchMetricPoint", field: "value")
        )
    }
}
