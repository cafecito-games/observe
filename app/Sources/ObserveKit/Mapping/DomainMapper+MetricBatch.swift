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

        var declaredNames: [String: String] = [:]
        declaredNames.reserveCapacity(request.queries.count + request.formulas.count)
        let wireQueries = try request.queries.enumerated().map { index, query in
            try encodeBatchQuery(query, index: index, declaredNames: &declaredNames)
        }
        let wireFormulas: [Components.Schemas.BatchMetricFormula]? =
            request.formulas.isEmpty
            ? nil
            : try request.formulas.enumerated().map { index, formula in
                try encodeBatchFormula(formula, index: index, declaredNames: &declaredNames)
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
        index: Int,
        declaredNames: inout [String: String]
    ) throws -> Components.Schemas.BatchMetricQuery {
        let name = query.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "queries[\(index)].name must not be empty")
        }
        try registerBatchIdentifier(name, kind: "query", field: "queries[\(index)].name", in: &declaredNames)
        try validateMetricFilterKeys(query.whereFilters, fieldPrefix: "queries[\(index)].where")
        let wireWhere: Components.Schemas.BatchMetricQuery._wherePayload? =
            query.whereFilters.isEmpty
            ? nil
            : Components.Schemas.BatchMetricQuery._wherePayload(additionalProperties: query.whereFilters)
        let project = optionalNonEmpty(query.project)

        switch query.source {
        case .metrics:
            return try encodeMetricSourceBatchQuery(
                query, index: index, name: name, project: project, wireWhere: wireWhere)
        case .logs:
            return try encodeLogSourceBatchQuery(
                query, index: index, name: name, project: project, wireWhere: wireWhere)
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
        var seenDimensions: Set<String> = []
        for dimension in query.groupBy {
            guard seenDimensions.insert(dimension).inserted else {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "queries[\(index)].group_by contains duplicate dimension '\(dimension)'"
                )
            }
        }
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
        index: Int,
        declaredNames: inout [String: String]
    ) throws -> Components.Schemas.BatchMetricFormula {
        let name = formula.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "formulas[\(index)].name must not be empty")
        }
        try registerBatchIdentifier(name, kind: "formula", field: "formulas[\(index)].name", in: &declaredNames)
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

        let wireCompare = try formula.compare.map { compare in
            try mapBatchFormulaCompareToWire(compare, formulaIndex: index)
        }

        return Components.Schemas.BatchMetricFormula(
            agg: formula.aggregation.map(mapBatchFormulaAggregationToWire),
            agg_order: formula.aggregationOrder.map(mapBatchFormulaAggOrderToWire),
            compare: wireCompare,
            expression: expression,
            name: name,
            output: mapBatchFormulaOutputToWire(formula.output),
            top: formula.top.map(Int64.init)
        )
    }

    private static func registerBatchIdentifier(
        _ name: String,
        kind: String,
        field: String,
        in declaredNames: inout [String: String]
    ) throws {
        if let existingKind = declaredNames[name] {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "\(field) duplicates '\(name)' (already declared as a \(existingKind))"
            )
        }
        declaredNames[name] = kind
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
        _ compare: DashboardCompareMode,
        formulaIndex: Int
    ) throws -> Components.Schemas.BatchMetricFormula.comparePayload {
        guard case .previousWindow = compare else {
            throw ObserveError.mappingFailed(
                type: "BatchMetricFormula",
                field: "formulas[\(formulaIndex)].compare",
                reason:
                    "unsupported batch formula compare mode '\(compare.rawValue)' (only 'previous_window' is supported)"
            )
        }
        return .previous_window
    }

    private static func mapBatchFormulaOutputToWire(
        _ output: BatchMetricOutput
    ) -> Components.Schemas.BatchMetricFormula.outputPayload {
        Components.Schemas.BatchMetricFormula.outputPayload(rawValue: output.rawValue) ?? .series
    }
}
