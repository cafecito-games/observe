// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Category of a trace facet field returned by `GET /v1/traces/facets`.
public enum TraceFacetFieldKind: String, Sendable, Hashable, Codable {
    case promoted
    case tag
}

/// Server-promoted trace facet dimensions exposed by `GET /v1/traces/facets`.
public enum TracePromotedFacetField: String, Sendable, Hashable, CaseIterable, Codable {
    case service
    case environment
    case operation
    case release
    case serverID = "server_id"
    case outcome
}

/// A single concrete facet value and its per-trace match count for a trace facet field.
public struct TraceFacetValue: Sendable, Hashable, Identifiable {
    public var id: String {
        value
    }

    public let value: String
    public let count: Int64

    public init(value: String, count: Int64) {
        self.value = value
        self.count = count
    }
}

/// Summary of matching trace coverage and top reported values for one promoted or tag field.
public struct TraceFacetField: Sendable, Hashable, Identifiable {
    /// Stable field identity disambiguating promoted fields from transaction tags sharing a name.
    public var id: String {
        "\(kind.rawValue):\(key)"
    }

    public let key: String
    public let kind: TraceFacetFieldKind
    public let matchingTraces: Int64
    public let values: [TraceFacetValue]
    public let valuesTruncated: Bool

    /// Strongly typed promoted field when ``kind`` is ``TraceFacetFieldKind/promoted``.
    public var promotedField: TracePromotedFacetField? {
        guard kind == .promoted else {
            return nil
        }
        return TracePromotedFacetField(rawValue: key)
    }

    public init(
        key: String,
        kind: TraceFacetFieldKind,
        matchingTraces: Int64,
        values: [TraceFacetValue],
        valuesTruncated: Bool = false
    ) {
        self.key = key
        self.kind = kind
        self.matchingTraces = matchingTraces
        self.values = values
        self.valuesTruncated = valuesTruncated
    }

    public init(
        promotedField: TracePromotedFacetField,
        matchingTraces: Int64,
        values: [TraceFacetValue],
        valuesTruncated: Bool = false
    ) {
        self.key = promotedField.rawValue
        self.kind = .promoted
        self.matchingTraces = matchingTraces
        self.values = values
        self.valuesTruncated = valuesTruncated
    }
}

/// Contextual trace facet discovery payload returned by `GET /v1/traces/facets`.
public struct TraceFacetsResult: Sendable, Hashable {
    public let from: Date
    public let to: Date
    public let matchingTraces: Int64
    public let fields: [TraceFacetField]
    public let fieldsTruncated: Bool
    /// Exact search coverage metadata returned when opted into `allow_partial=true`, or `nil`
    /// when omitted by a strict response or legacy server.
    public let coverage: TraceQueryCoverage?

    public init(
        from: Date,
        to: Date,
        matchingTraces: Int64,
        fields: [TraceFacetField],
        fieldsTruncated: Bool = false,
        coverage: TraceQueryCoverage? = nil
    ) {
        self.from = from
        self.to = to
        self.matchingTraces = matchingTraces
        self.fields = fields
        self.fieldsTruncated = fieldsTruncated
        self.coverage = coverage
    }

    /// Promoted trace fields in server-returned order.
    public var promotedFields: [TraceFacetField] {
        fields.filter { $0.kind == .promoted }
    }

    /// Discovered transaction tag fields in server-returned order.
    public var tagFields: [TraceFacetField] {
        fields.filter { $0.kind == .tag }
    }

    /// Looks up a promoted facet field by typed ``TracePromotedFacetField``.
    public func promotedField(_ field: TracePromotedFacetField) -> TraceFacetField? {
        fields.first(where: { $0.kind == .promoted && $0.key == field.rawValue })
    }

    /// Looks up a discovered transaction tag facet field by key.
    public func tagField(key: String) -> TraceFacetField? {
        fields.first(where: { $0.kind == .tag && $0.key == key })
    }
}

/// Domain-level query specification for contextual trace facets (`GET /v1/traces/facets`).
public struct TraceFacetQuery: Sendable, Hashable {
    public let filter: TraceSummaryFilter
    public let fieldLimit: Int?
    public let valueLimit: Int?
    /// Whether the caller opts into partial recent-window coverage when candidate discovery hits
    /// the server's materialized trace limit. Defaults to `false` (strict mode).
    public let allowPartial: Bool

    public var project: String? { filter.project }
    public var timeRange: TimeRange? { filter.timeRange }
    public var queryText: String? { filter.queryText }
    public var services: [String] { filter.services }
    public var environment: String? { filter.environment }
    public var release: String? { filter.release }
    public var operations: [String] { filter.operations }
    public var serverID: String? { filter.serverID }
    public var errorsOnly: Bool { filter.errorsOnly }
    public var minimumDurationMilliseconds: Double? { filter.minimumDurationMilliseconds }
    public var maximumDurationMilliseconds: Double? { filter.maximumDurationMilliseconds }
    public var tags: [TraceTagPredicate] { filter.tags }

    public init(
        filter: TraceSummaryFilter = TraceSummaryFilter(),
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil,
        allowPartial: Bool = false
    ) {
        self.filter = filter
        self.fieldLimit = fieldLimit
        self.valueLimit = valueLimit
        self.allowPartial = allowPartial
    }

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        queryText: String? = nil,
        services: [String] = [],
        environment: String? = nil,
        release: String? = nil,
        operations: [String] = [],
        serverID: String? = nil,
        errorsOnly: Bool = false,
        minimumDurationMilliseconds: Double? = nil,
        maximumDurationMilliseconds: Double? = nil,
        tags: [TraceTagPredicate] = [],
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil,
        allowPartial: Bool = false
    ) {
        self.filter = TraceSummaryFilter(
            project: project,
            timeRange: timeRange,
            queryText: queryText,
            services: services,
            environment: environment,
            release: release,
            operations: operations,
            serverID: serverID,
            errorsOnly: errorsOnly,
            minimumDurationMilliseconds: minimumDurationMilliseconds,
            maximumDurationMilliseconds: maximumDurationMilliseconds,
            tags: tags
        )
        self.fieldLimit = fieldLimit
        self.valueLimit = valueLimit
        self.allowPartial = allowPartial
    }
}
