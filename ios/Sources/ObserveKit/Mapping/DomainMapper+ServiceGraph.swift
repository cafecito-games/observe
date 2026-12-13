// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Service Graph Query Encoding

    internal static func makeServiceGraphQueryInput(
        _ query: ServiceGraphQuery,
        now: Date
    ) throws -> Operations.queryServiceGraph.Input.Query {
        let trimmedProject = query.project.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedProject.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "project is required")
        }

        let validatedLimit: Int64?
        if let limit = query.limit {
            guard limit >= 0 && limit <= ServiceGraphQuery.maxLimit else {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "limit must be between 0 and \(ServiceGraphQuery.maxLimit)"
                )
            }
            validatedLimit = limit > 0 ? Int64(limit) : nil
        } else {
            validatedLimit = nil
        }

        let resolvedWindow = try resolveServiceGraphTimeWindow(query.timeRange, now: now)

        return Operations.queryServiceGraph.Input.Query(
            project: trimmedProject,
            from: resolvedWindow?.from,
            to: resolvedWindow?.to,
            limit: validatedLimit
        )
    }

    private static func resolveServiceGraphTimeWindow(
        _ timeRange: TimeRange?,
        now: Date
    ) throws -> (from: Date, to: Date)? {
        guard let timeRange else {
            return nil
        }

        switch timeRange {
        case .relative(let duration):
            guard duration.isFinite, duration > 0 else {
                throw ObserveError.badRequest(statusCode: 400, message: "time range duration must be positive")
            }
        case .absolute(let from, let to):
            guard
                from.timeIntervalSinceReferenceDate.isFinite,
                to.timeIntervalSinceReferenceDate.isFinite,
                to > from
            else {
                throw ObserveError.badRequest(statusCode: 400, message: "to must be strictly after from")
            }
        }

        let parameters = timeRange.queryParameters(now: now)
        guard
            parameters.from.timeIntervalSinceReferenceDate.isFinite,
            parameters.to.timeIntervalSinceReferenceDate.isFinite,
            parameters.to > parameters.from
        else {
            throw ObserveError.badRequest(statusCode: 400, message: "to must be strictly after from")
        }
        return (from: parameters.from, to: parameters.to)
    }

    // MARK: - Service Graph Response Mapping

    internal static func mapServiceGraph(
        _ dto: Components.Schemas.ServiceGraph
    ) throws -> ServiceGraph {
        let projectID = try requireNonEmpty(dto.project_id, typeName: "ServiceGraph", field: "project_id")
        guard
            dto.from.timeIntervalSinceReferenceDate.isFinite,
            dto.to.timeIntervalSinceReferenceDate.isFinite,
            dto.to > dto.from
        else {
            throw MappingError(
                typeName: "ServiceGraph",
                field: "to",
                reason: "end timestamp must be strictly after start timestamp"
            )
        }

        let coverage = try mapServiceGraphCoverage(dto.coverage)
        let edges = try mapServiceGraphEdges(dto.edges)

        return ServiceGraph(
            projectID: projectID,
            from: dto.from,
            to: dto.to,
            edges: edges,
            samplingUnknown: dto.sampling_unknown,
            truncated: dto.truncated,
            coverage: coverage
        )
    }

    private static func mapServiceGraphCoverage(
        _ dto: Components.Schemas.ServiceGraphCoverage
    ) throws -> ServiceGraphCoverage {
        let coverage = ServiceGraphCoverage(
            scannedSpans: try requireNonNegativeInt(
                dto.scanned_spans,
                typeName: "ServiceGraphCoverage",
                field: "scanned_spans"
            ),
            duplicates: try requireNonNegativeInt(
                dto.duplicates,
                typeName: "ServiceGraphCoverage",
                field: "duplicates"
            ),
            invalidSpans: try requireNonNegativeInt(
                dto.invalid_spans,
                typeName: "ServiceGraphCoverage",
                field: "invalid_spans"
            ),
            ambiguousSpans: try requireNonNegativeInt(
                dto.ambiguous_spans,
                typeName: "ServiceGraphCoverage",
                field: "ambiguous_spans"
            ),
            orphans: try requireNonNegativeInt(
                dto.orphans,
                typeName: "ServiceGraphCoverage",
                field: "orphans"
            ),
            ambiguousParents: try requireNonNegativeInt(
                dto.ambiguous_parents,
                typeName: "ServiceGraphCoverage",
                field: "ambiguous_parents"
            ),
            missingService: try requireNonNegativeInt(
                dto.missing_service,
                typeName: "ServiceGraphCoverage",
                field: "missing_service"
            ),
            sameService: try requireNonNegativeInt(
                dto.same_service,
                typeName: "ServiceGraphCoverage",
                field: "same_service"
            ),
            scanTruncated: dto.scan_truncated,
            edgesTruncated: dto.edges_truncated
        )
        try validateServiceGraphCoverageTotals(coverage)
        return coverage
    }

    private static func mapServiceGraphEdges(
        _ rawEdges: [Components.Schemas.ServiceGraphEdge]
    ) throws -> [ServiceGraphEdge] {
        var mappedEdges: [ServiceGraphEdge] = []
        mappedEdges.reserveCapacity(rawEdges.count)
        var seenDirections: Set<ServiceGraphEdge.DirectedEdgeID> = []
        seenDirections.reserveCapacity(rawEdges.count)

        for (index, edgeDTO) in rawEdges.enumerated() {
            let edge = try mapServiceGraphEdge(edgeDTO, index: index)
            guard seenDirections.insert(edge.id).inserted else {
                throw MappingError(
                    typeName: "ServiceGraph",
                    field: "edges[\(index)]",
                    reason: "duplicate directed edge '\(edge.source)' -> '\(edge.target)'"
                )
            }
            mappedEdges.append(edge)
        }
        try validateServiceGraphAggregateCalls(mappedEdges)
        return mappedEdges
    }

    private static func mapServiceGraphEdge(
        _ dto: Components.Schemas.ServiceGraphEdge,
        index: Int
    ) throws -> ServiceGraphEdge {
        let prefix = "edges[\(index)]"
        let (source, target) = try mapEdgeEndpoints(dto, prefix: prefix)
        let counts = try mapEdgeCounts(dto, prefix: prefix)
        let callsPerSecond = try requireNonNegativeFiniteDouble(
            dto.calls_per_second,
            typeName: "ServiceGraphEdge",
            field: "\(prefix).calls_per_second"
        )
        let errorFraction = try mapOptionalErrorFraction(
            dto.error_fraction,
            calls: counts.calls,
            unknownOutcomes: counts.unknownOutcomes,
            field: "\(prefix).error_fraction"
        )
        let p95Milliseconds = try mapOptionalP95Milliseconds(
            dto.p95_ms,
            calls: counts.calls,
            missingDurations: counts.missingDurations,
            field: "\(prefix).p95_ms"
        )
        let examples = try mapServiceGraphExamples(dto.examples, edgePrefix: prefix)

        return ServiceGraphEdge(
            source: source,
            target: target,
            calls: counts.calls,
            callsPerSecond: callsPerSecond,
            errors: counts.errors,
            unknownOutcomes: counts.unknownOutcomes,
            errorFraction: errorFraction,
            missingDurations: counts.missingDurations,
            p95Milliseconds: p95Milliseconds,
            examples: examples,
            examplesTruncated: dto.examples_truncated
        )
    }

    private struct ValidatedEdgeCounts {
        let calls: Int
        let errors: Int
        let unknownOutcomes: Int
        let missingDurations: Int
    }

    private static func mapEdgeEndpoints(
        _ dto: Components.Schemas.ServiceGraphEdge,
        prefix: String
    ) throws -> (source: String, target: String) {
        let source = try requireNonEmpty(dto.source, typeName: "ServiceGraphEdge", field: "\(prefix).source")
        let target = try requireNonEmpty(dto.target, typeName: "ServiceGraphEdge", field: "\(prefix).target")
        guard source != target else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: "\(prefix).target",
                reason: "edge source and target must be distinct services"
            )
        }
        return (source: source, target: target)
    }

    private static func mapEdgeCounts(
        _ dto: Components.Schemas.ServiceGraphEdge,
        prefix: String
    ) throws -> ValidatedEdgeCounts {
        let positiveCalls = try requirePositive(dto.calls, typeName: "ServiceGraphEdge", field: "\(prefix).calls")
        guard let calls = Int(exactly: positiveCalls) else {
            throw MappingError(typeName: "ServiceGraphEdge", field: "\(prefix).calls", reason: "calls overflows Int")
        }
        let errors = try requireNonNegativeInt(dto.errors, typeName: "ServiceGraphEdge", field: "\(prefix).errors")
        let unknownOutcomes = try requireNonNegativeInt(
            dto.unknown_outcomes,
            typeName: "ServiceGraphEdge",
            field: "\(prefix).unknown_outcomes"
        )
        let (outcomeSum, outcomeOverflow) = errors.addingReportingOverflow(unknownOutcomes)
        guard !outcomeOverflow, outcomeSum <= calls else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: "\(prefix).errors",
                reason: "errors plus unknown_outcomes must not exceed calls"
            )
        }
        let missingDurations = try requireNonNegativeInt(
            dto.missing_durations,
            typeName: "ServiceGraphEdge",
            field: "\(prefix).missing_durations"
        )
        guard missingDurations <= calls else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: "\(prefix).missing_durations",
                reason: "missing_durations must not exceed calls"
            )
        }
        return ValidatedEdgeCounts(
            calls: calls,
            errors: errors,
            unknownOutcomes: unknownOutcomes,
            missingDurations: missingDurations
        )
    }

    private static func mapOptionalErrorFraction(
        _ rawValue: Double?,
        calls: Int,
        unknownOutcomes: Int,
        field: String
    ) throws -> Double? {
        guard let rawValue else {
            return nil
        }
        guard unknownOutcomes < calls else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: field,
                reason: "error_fraction must be absent when all outcomes are unknown"
            )
        }
        let finite = try requireFinite(rawValue, typeName: "ServiceGraphEdge", field: field)
        guard finite >= 0 && finite <= 1 else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: field,
                reason: "error_fraction must be within 0...1 (got \(finite))"
            )
        }
        return finite
    }

    private static func mapOptionalP95Milliseconds(
        _ rawValue: Double?,
        calls: Int,
        missingDurations: Int,
        field: String
    ) throws -> Double? {
        guard let rawValue else {
            return nil
        }
        guard missingDurations < calls else {
            throw MappingError(
                typeName: "ServiceGraphEdge",
                field: field,
                reason: "p95_ms must be absent when all durations are missing"
            )
        }
        return try requireNonNegativeFiniteDouble(rawValue, typeName: "ServiceGraphEdge", field: field)
    }

    private static func requireNonNegativeFiniteDouble(
        _ rawValue: Double,
        typeName: String,
        field: String
    ) throws -> Double {
        let finite = try requireFinite(rawValue, typeName: typeName, field: field)
        guard finite >= 0 else {
            throw MappingError(
                typeName: typeName,
                field: field,
                reason: "must be non-negative (got \(finite))"
            )
        }
        return finite
    }

    private static func mapServiceGraphExamples(
        _ rawExamples: [Components.Schemas.ServiceGraphExample],
        edgePrefix: String
    ) throws -> [ServiceGraphExample] {
        var examples: [ServiceGraphExample] = []
        examples.reserveCapacity(rawExamples.count)
        var seenTraceIDs: Set<String> = []
        seenTraceIDs.reserveCapacity(rawExamples.count)

        for (index, exampleDTO) in rawExamples.enumerated() {
            let examplePrefix = "\(edgePrefix).examples[\(index)]"
            let projectID = try requireNonEmpty(
                exampleDTO.project_id,
                typeName: "ServiceGraphExample",
                field: "\(examplePrefix).project_id"
            )
            let traceID = try requireNonEmpty(
                exampleDTO.trace_id,
                typeName: "ServiceGraphExample",
                field: "\(examplePrefix).trace_id"
            )
            guard seenTraceIDs.insert(traceID).inserted else {
                throw MappingError(
                    typeName: "ServiceGraphExample",
                    field: "\(examplePrefix).trace_id",
                    reason: "duplicate example trace_id '\(traceID)' on edge"
                )
            }
            examples.append(ServiceGraphExample(projectID: projectID, traceID: traceID))
        }
        return examples
    }
}
