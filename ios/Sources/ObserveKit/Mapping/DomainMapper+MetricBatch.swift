// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Batch Metrics Wire Encoding

    internal static func makeBatchMetricsRequestBody(
        _ request: BatchMetricsRequest,
        now: Date
    ) throws -> Components.Schemas.BatchMetricsRequest {
        let resolvedWindow = request.timeRange.queryParameters(now: now, step: request.step)
        guard resolvedWindow.to > resolvedWindow.from else {
            throw ObserveError.badRequest(statusCode: 400, message: "'to' must be after 'from'")
        }

        let encodedStep = try encodeBatchStep(request.step)
        try validateBatchCounts(request)

        let wireQueries = try request.queries.enumerated().map { index, query in
            try encodeBatchQuery(query, index: index)
        }
        let wireFormulas: [Components.Schemas.BatchMetricFormula]? =
            request.formulas.isEmpty
            ? nil
            : try request.formulas.enumerated().map { index, formula in
                try encodeBatchFormula(formula, index: index)
            }

        return Components.Schemas.BatchMetricsRequest(
            formulas: wireFormulas,
            from: resolvedWindow.from,
            include_queries: request.includeQueries ? true : nil,
            queries: wireQueries,
            step: encodedStep,
            to: resolvedWindow.to
        )
    }

    private static func encodeBatchStep(_ rawStep: TimeInterval?) throws -> String? {
        guard let rawStep else {
            return nil
        }
        guard rawStep.isFinite, rawStep > 0 else {
            throw ObserveError.badRequest(statusCode: 400, message: "'step' must be a positive duration")
        }
        let maxSupportedSeconds = Double(Int64.max / 1_000_000_000)
        guard rawStep <= maxSupportedSeconds else {
            throw ObserveError.badRequest(statusCode: 400, message: "'step' exceeds supported duration range")
        }
        let nanoseconds = Int64((rawStep * 1_000_000_000).rounded())
        guard nanoseconds % 1_000_000_000 == 0 else {
            throw ObserveError.badRequest(statusCode: 400, message: "'step' must be a whole number of seconds")
        }
        let clampedStep = max(rawStep, TimeRange.minimumStep)
        return TimeRange.formatGoDuration(clampedStep)
    }

    private static func validateBatchCounts(_ request: BatchMetricsRequest) throws {
        guard !request.queries.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "batch request must declare at least one query")
        }
        guard request.queries.count <= BatchMetricsRequest.maxQueries else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "batch request exceeds maximum of \(BatchMetricsRequest.maxQueries) queries"
            )
        }
        guard request.formulas.count <= BatchMetricsRequest.maxFormulas else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "batch request exceeds maximum of \(BatchMetricsRequest.maxFormulas) formulas"
            )
        }
        guard !request.formulas.isEmpty || request.includeQueries else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "batch request must declare at least one formula when include_queries is false"
            )
        }
    }

    private static func encodeBatchQuery(
        _ query: BatchMetricQuery,
        index: Int
    ) throws -> Components.Schemas.BatchMetricQuery {
        let name = query.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "queries[\(index)].name must not be empty")
        }
        try validateMetricFilterKeys(query.whereFilters, fieldPrefix: "queries[\(index)].where")
        let wireWhere: Components.Schemas.BatchMetricQuery._wherePayload? =
            query.whereFilters.isEmpty
            ? nil
            : Components.Schemas.BatchMetricQuery._wherePayload(additionalProperties: query.whereFilters)
        let project = optionalNonEmpty(query.project)

        switch query.source {
        case .metrics:
            return try encodeMetricSourceBatchQuery(
                query,
                index: index,
                name: name,
                project: project,
                wireWhere: wireWhere
            )
        case .logs:
            return try encodeLogSourceBatchQuery(
                query,
                index: index,
                name: name,
                project: project,
                wireWhere: wireWhere
            )
        }
    }

    private static func encodeMetricSourceBatchQuery(
        _ query: BatchMetricQuery,
        index: Int,
        name: String,
        project: String?,
        wireWhere: Components.Schemas.BatchMetricQuery._wherePayload?
    ) throws -> Components.Schemas.BatchMetricQuery {
        guard let metric = optionalNonEmpty(query.metric) else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].metric is required when source is metrics"
            )
        }
        if optionalNonEmpty(query.search) != nil {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].q is only valid when source is logs"
            )
        }
        if !query.levels.isEmpty {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].levels is only valid when source is logs"
            )
        }
        try validateMetricGroupByDimensions(query.groupBy, fieldPrefix: "queries[\(index)].group_by")
        return Components.Schemas.BatchMetricQuery(
            agg: query.aggregation.map(mapBatchQueryAggregationToWire),
            group_by: query.groupBy.isEmpty ? nil : query.groupBy,
            levels: nil,
            metric: metric,
            name: name,
            project: project,
            q: nil,
            source: .metrics,
            _where: wireWhere
        )
    }

    private static func encodeLogSourceBatchQuery(
        _ query: BatchMetricQuery,
        index: Int,
        name: String,
        project: String?,
        wireWhere: Components.Schemas.BatchMetricQuery._wherePayload?
    ) throws -> Components.Schemas.BatchMetricQuery {
        if optionalNonEmpty(query.metric) != nil {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].metric cannot be set when source is logs"
            )
        }
        if query.aggregation != nil {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].agg cannot be set when source is logs"
            )
        }
        if !query.groupBy.isEmpty {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "queries[\(index)].group_by cannot be set when source is logs"
            )
        }
        return Components.Schemas.BatchMetricQuery(
            agg: nil,
            group_by: nil,
            levels: query.levels.isEmpty ? nil : query.levels.map(\.rawValue),
            metric: nil,
            name: name,
            project: project,
            q: optionalNonEmpty(query.search),
            source: .logs,
            _where: wireWhere
        )
    }

    private static func encodeBatchFormula(
        _ formula: BatchMetricFormula,
        index: Int
    ) throws -> Components.Schemas.BatchMetricFormula {
        let name = formula.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "formulas[\(index)].name must not be empty")
        }
        let expression = formula.expression.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !expression.isEmpty else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "formulas[\(index)].expression must not be empty"
            )
        }
        if let top = formula.top, top < 0 {
            throw ObserveError.badRequest(statusCode: 400, message: "formulas[\(index)].top must be non-negative")
        }
        if formula.output == .series {
            if formula.aggregationOrder != nil {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "formulas[\(index)].agg_order is only valid when output is scalar"
                )
            }
            if formula.compare != nil {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "formulas[\(index)].compare is only valid when output is scalar"
                )
            }
        }

        return Components.Schemas.BatchMetricFormula(
            agg: formula.aggregation.map(mapBatchFormulaAggregationToWire),
            agg_order: formula.aggregationOrder.map(mapBatchFormulaAggOrderToWire),
            compare: formula.compare.map(mapBatchFormulaCompareToWire),
            expression: expression,
            name: name,
            output: mapBatchFormulaOutputToWire(formula.output),
            top: formula.top.map(Int64.init)
        )
    }

    private static func mapBatchQueryAggregationToWire(
        _ aggregation: MetricAggregation
    ) -> Components.Schemas.BatchMetricQuery.aggPayload {
        Components.Schemas.BatchMetricQuery.aggPayload(rawValue: aggregation.rawValue) ?? .avg
    }

    private static func mapBatchFormulaAggregationToWire(
        _ aggregation: MetricAggregation
    ) -> Components.Schemas.BatchMetricFormula.aggPayload {
        Components.Schemas.BatchMetricFormula.aggPayload(rawValue: aggregation.rawValue) ?? .avg
    }

    private static func mapBatchFormulaAggOrderToWire(
        _ order: DashboardAggregationOrder
    ) -> Components.Schemas.BatchMetricFormula.agg_orderPayload {
        Components.Schemas.BatchMetricFormula.agg_orderPayload(rawValue: order.rawValue) ?? .before
    }

    private static func mapBatchFormulaCompareToWire(
        _ compare: DashboardCompareMode
    ) -> Components.Schemas.BatchMetricFormula.comparePayload {
        Components.Schemas.BatchMetricFormula.comparePayload(rawValue: compare.rawValue) ?? .previous_window
    }

    private static func mapBatchFormulaOutputToWire(
        _ output: BatchMetricOutput
    ) -> Components.Schemas.BatchMetricFormula.outputPayload {
        Components.Schemas.BatchMetricFormula.outputPayload(rawValue: output.rawValue) ?? .series
    }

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
