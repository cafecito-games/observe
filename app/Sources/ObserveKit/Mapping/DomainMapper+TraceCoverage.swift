// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct RawTraceQueryCoverageEnvelope: Decodable, Sendable {
    let coverage: RawTraceQueryCoverage?

    enum CodingKeys: String, CodingKey {
        case coverage
    }

    init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        if container.contains(.coverage) {
            self.coverage = try container.decode(RawTraceQueryCoverage.self, forKey: .coverage)
        } else {
            self.coverage = nil
        }
    }
}

internal struct RawTraceFacetsCoverageEnvelope: Decodable, Sendable {
    let from: String?
    let to: String?
    let coverage: RawTraceQueryCoverage?

    enum CodingKeys: String, CodingKey {
        case from
        case to
        case coverage
    }

    init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        if container.contains(.coverage) {
            self.coverage = try container.decode(RawTraceQueryCoverage.self, forKey: .coverage)
            self.from = try container.decode(String.self, forKey: .from)
            self.to = try container.decode(String.self, forKey: .to)
        } else {
            self.coverage = nil
            self.from = nil
            self.to = nil
        }
    }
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

    init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.partial = try container.decode(Bool.self, forKey: .partial)
        if container.contains(.reason) {
            self.reason = try container.decode(String.self, forKey: .reason)
        } else {
            self.reason = nil
        }
        self.requestedFrom = try container.decode(String.self, forKey: .requestedFrom)
        self.requestedTo = try container.decode(String.self, forKey: .requestedTo)
        self.effectiveFrom = try container.decode(String.self, forKey: .effectiveFrom)
        self.effectiveTo = try container.decode(String.self, forKey: .effectiveTo)
        self.candidatesExamined = try container.decode(Int64.self, forKey: .candidatesExamined)
        self.candidateLimit = try container.decode(Int64.self, forKey: .candidateLimit)
    }
}

extension DomainMapper {
    internal static func decodeRawTraceCoverage(from data: Data) throws -> RawTraceQueryCoverage? {
        try JSONDecoder().decode(RawTraceQueryCoverageEnvelope.self, from: data).coverage
    }

    internal static func decodeRawTraceFacetsCoverage(from data: Data) throws -> RawTraceFacetsCoverageEnvelope {
        try JSONDecoder().decode(RawTraceFacetsCoverageEnvelope.self, from: data)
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

    internal static func validateFacetCoverageWindowMatch(
        dto: Components.Schemas.TraceFacetsResponse,
        rawEnvelope: RawTraceFacetsCoverageEnvelope?,
        coverage: TraceQueryCoverage
    ) throws {
        let responseFrom: TraceCoverageTimestamp
        let responseTo: TraceCoverageTimestamp
        if let rawFrom = rawEnvelope?.from, let rawTo = rawEnvelope?.to {
            responseFrom = try requireExactCoverageTimestamp(rawFrom, field: "from")
            responseTo = try requireExactCoverageTimestamp(rawTo, field: "to")
        } else {
            responseFrom = TraceCoverageTimestamp(date: dto.from)
            responseTo = TraceCoverageTimestamp(date: dto.to)
        }
        guard responseFrom == coverage.requestedFromTimestamp else {
            throw MappingError(
                typeName: "TraceFacetsResponse",
                field: "coverage.requested_from",
                reason: "coverage requested_from must match response from"
            )
        }
        guard responseTo == coverage.requestedToTimestamp else {
            throw MappingError(
                typeName: "TraceFacetsResponse",
                field: "coverage.requested_to",
                reason: "coverage requested_to must match response to"
            )
        }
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
}
