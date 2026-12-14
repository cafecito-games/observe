// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct RawTraceQueryCoverageEnvelope: Decodable, Sendable {
    let coverage: RawTraceQueryCoverage?
}

internal struct RawTraceQueryCoverage: Decodable, Sendable {
    let partial: Bool
    let reason: String?
    let requestedFrom: String
    let requestedTo: String
    let effectiveFrom: String
    let effectiveTo: String
    let candidatesExamined: Int64
    let candidateLimit: Int64

    enum CodingKeys: String, CodingKey {
        case partial
        case reason
        case requestedFrom = "requested_from"
        case requestedTo = "requested_to"
        case effectiveFrom = "effective_from"
        case effectiveTo = "effective_to"
        case candidatesExamined = "candidates_examined"
        case candidateLimit = "candidate_limit"
    }
}

extension DomainMapper {
    // MARK: - Trace Summaries & Facets

    internal static func mapTraceSummary(_ dto: Components.Schemas.TraceSummary) throws -> TraceSummary {
        let traceID = try requireNonEmpty(dto.trace_id, typeName: "TraceSummary", field: "trace_id")
        let name = try requireNonEmpty(dto.name, typeName: "TraceSummary", field: "name")
        guard dto.last_activity_at >= dto.started_at else {
            throw MappingError(
                typeName: "TraceSummary",
                field: "last_activity_at",
                reason: "last_activity_at must not precede started_at"
            )
        }
        let durationMilliseconds = try requireNonNegativeTraceDuration(dto.duration_ms)
        let services = try dto.services.enumerated().map { index, rawService in
            try requireNonEmpty(rawService, typeName: "TraceSummary", field: "services[\(index)]")
        }

        return TraceSummary(
            traceID: traceID,
            projectID: optionalNonEmpty(dto.project_id),
            name: name,
            startedAt: dto.started_at,
            lastActivityAt: dto.last_activity_at,
            durationMilliseconds: durationMilliseconds,
            services: services,
            spanCount: try requireNonNegativeInt(dto.span_count, typeName: "TraceSummary", field: "span_count"),
            transactionCount: try requireNonNegativeInt(
                dto.transaction_count,
                typeName: "TraceSummary",
                field: "transaction_count"
            ),
            errorCount: try requireNonNegativeInt(dto.error_count, typeName: "TraceSummary", field: "error_count"),
            environment: optionalNonEmpty(dto.environment),
            release: optionalNonEmpty(dto.release)
        )
    }

    private static func requireNonNegativeTraceDuration(_ rawMilliseconds: Double) throws -> Double {
        let duration = try requireFinite(rawMilliseconds, typeName: "TraceSummary", field: "duration_ms")
        guard duration >= 0 else {
            throw MappingError(
                typeName: "TraceSummary",
                field: "duration_ms",
                reason: "must be non-negative (got \(duration))"
            )
        }
        return duration
    }

    internal static func decodeRawTraceCoverage(from data: Data) throws -> RawTraceQueryCoverage? {
        try JSONDecoder().decode(RawTraceQueryCoverageEnvelope.self, from: data).coverage
    }

    internal static func mapTraceQueryCoverage(
        dto: Components.Schemas.TraceQueryCoverage?,
        raw: RawTraceQueryCoverage?,
        allowPartial: Bool
    ) throws -> TraceQueryCoverage? {
        if let raw {
            let reason = try parseTraceCoverageReason(raw.reason)
            let coverage = TraceQueryCoverage(
                isPartial: raw.partial,
                reason: reason,
                requestedFromTimestamp: try requireExactCoverageTimestamp(
                    raw.requestedFrom,
                    field: "requested_from"
                ),
                requestedToTimestamp: try requireExactCoverageTimestamp(
                    raw.requestedTo,
                    field: "requested_to"
                ),
                effectiveFromTimestamp: try requireExactCoverageTimestamp(
                    raw.effectiveFrom,
                    field: "effective_from"
                ),
                effectiveToTimestamp: try requireExactCoverageTimestamp(
                    raw.effectiveTo,
                    field: "effective_to"
                ),
                candidatesExamined: raw.candidatesExamined,
                candidateLimit: raw.candidateLimit
            )
            try coverage.validate(allowPartial: allowPartial)
            return coverage
        }

        guard let dto else {
            return nil
        }

        let reason: TraceCoverageReason? = dto.reason.map { wireReason in
            switch wireReason {
            case .materialized_trace_limit:
                return .materializedTraceLimit
            }
        }
        let coverage = TraceQueryCoverage(
            isPartial: dto.partial,
            reason: reason,
            requestedFrom: dto.requested_from,
            requestedTo: dto.requested_to,
            effectiveFrom: dto.effective_from,
            effectiveTo: dto.effective_to,
            candidatesExamined: dto.candidates_examined,
            candidateLimit: dto.candidate_limit
        )
        try coverage.validate(allowPartial: allowPartial)
        return coverage
    }

    private static func parseTraceCoverageReason(_ rawReason: String?) throws -> TraceCoverageReason? {
        guard let rawReason else {
            return nil
        }
        guard let parsed = TraceCoverageReason(rawValue: rawReason) else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: "reason",
                reason: "unrecognized coverage reason '\(rawReason)'"
            )
        }
        return parsed
    }

    private static func requireExactCoverageTimestamp(
        _ rawTimestamp: String,
        field: String
    ) throws -> TraceCoverageTimestamp {
        guard let parsed = TraceCoverageTimestamp.parseRFC3339(rawTimestamp) else {
            throw MappingError(
                typeName: "TraceQueryCoverage",
                field: field,
                reason: "invalid RFC 3339 timestamp '\(rawTimestamp)'"
            )
        }
        return parsed
    }

    internal static func mapTracePage(
        _ dto: Components.Schemas.TracePage,
        rawCoverage: RawTraceQueryCoverage? = nil,
        allowPartial: Bool = true
    ) throws -> TracePage {
        let summaries = try dto.traces.map(mapTraceSummary)
        var seenTraceIDs: Set<String> = []
        seenTraceIDs.reserveCapacity(summaries.count)
        for summary in summaries {
            guard seenTraceIDs.insert(summary.traceID).inserted else {
                throw MappingError(
                    typeName: "TracePage",
                    field: "traces",
                    reason: "duplicate trace_id '\(summary.traceID)' within page"
                )
            }
        }

        let nextCursor = try mapOpaqueCursor(dto.next_cursor, hasMore: dto.has_more)
        let coverage = try mapTraceQueryCoverage(
            dto: dto.coverage,
            raw: rawCoverage,
            allowPartial: allowPartial
        )
        return TracePage(
            traces: summaries,
            nextCursor: nextCursor,
            hasMore: dto.has_more,
            coverage: coverage
        )
    }

    internal static func mapTraceFacetValue(_ dto: Components.Schemas.TraceFacetValue) throws -> TraceFacetValue {
        guard !dto.value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw MappingError(
                typeName: "TraceFacetValue",
                field: "value",
                reason: "facet value must not be empty"
            )
        }
        let count = try requireNonNegative(dto.count, typeName: "TraceFacetValue", field: "count")
        return TraceFacetValue(value: dto.value, count: count)
    }

    internal static func mapTraceFacetField(_ dto: Components.Schemas.TraceFacetField) throws -> TraceFacetField {
        let key = try requireNonEmpty(dto.key, typeName: "TraceFacetField", field: "key")
        let matchingTraces = try requireNonNegative(
            dto.matching_traces,
            typeName: "TraceFacetField",
            field: "matching_traces"
        )
        let kind: TraceFacetFieldKind
        switch dto.kind {
        case .promoted:
            guard TracePromotedFacetField(rawValue: key) != nil else {
                throw MappingError(
                    typeName: "TraceFacetField",
                    field: "key",
                    reason: "unrecognized promoted trace facet field '\(key)'"
                )
            }
            kind = .promoted
        case .tag:
            kind = .tag
        }

        let values = try dto.values.map(mapTraceFacetValue)
        var seenValues: Set<String> = []
        seenValues.reserveCapacity(values.count)
        for item in values {
            guard seenValues.insert(item.value).inserted else {
                throw MappingError(
                    typeName: "TraceFacetField",
                    field: "values",
                    reason: "duplicate facet value '\(item.value)' in field '\(key)'"
                )
            }
        }

        return TraceFacetField(
            key: key,
            kind: kind,
            matchingTraces: matchingTraces,
            values: values,
            valuesTruncated: dto.values_truncated
        )
    }

    internal static func mapTraceFacets(
        _ dto: Components.Schemas.TraceFacetsResponse,
        rawCoverage: RawTraceQueryCoverage? = nil,
        allowPartial: Bool = true
    ) throws -> TraceFacetsResult {
        guard dto.to >= dto.from else {
            throw MappingError(
                typeName: "TraceFacetsResponse",
                field: "to",
                reason: "end timestamp must not precede start timestamp"
            )
        }
        let matchingTraces = try requireNonNegative(
            dto.matching_traces,
            typeName: "TraceFacetsResponse",
            field: "matching_traces"
        )
        let mappedFields = try dto.fields.map(mapTraceFacetField)
        var seenFieldIDs: Set<String> = []
        seenFieldIDs.reserveCapacity(mappedFields.count)
        for field in mappedFields {
            guard seenFieldIDs.insert(field.id).inserted else {
                throw MappingError(
                    typeName: "TraceFacetsResponse",
                    field: "fields",
                    reason: "duplicate facet field '\(field.id)'"
                )
            }
        }

        let coverage = try mapTraceQueryCoverage(
            dto: dto.coverage,
            raw: rawCoverage,
            allowPartial: allowPartial
        )

        return TraceFacetsResult(
            from: dto.from,
            to: dto.to,
            matchingTraces: matchingTraces,
            fields: mappedFields,
            fieldsTruncated: dto.fields_truncated,
            coverage: coverage
        )
    }

    private static func mapOpaqueCursor(_ rawCursor: String?, hasMore: Bool) throws -> String? {
        guard let rawCursor else {
            if hasMore {
                throw MappingError(
                    typeName: "TracePage",
                    field: "next_cursor",
                    reason: "has_more is true but next_cursor is missing"
                )
            }
            return nil
        }

        let trimmed = rawCursor.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            if hasMore {
                throw MappingError(
                    typeName: "TracePage",
                    field: "next_cursor",
                    reason: "has_more is true but next_cursor is empty"
                )
            }
            return nil
        }
        return rawCursor
    }
}
