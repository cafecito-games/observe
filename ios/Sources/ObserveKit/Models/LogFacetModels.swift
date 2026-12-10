// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// A single concrete facet value and its matching log count for a discovered log field.
public struct LogFacetValue: Sendable, Hashable, Identifiable {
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

/// Summary of matching log coverage and top reported values for one promoted or attribute field.
public struct LogFacetField: Sendable, Hashable, Identifiable {
    /// Stable canonical field identity (`service`, `attr.region`, etc.).
    public var id: String {
        field.canonicalKey
    }

    public let field: LogPredicateField
    public let key: String
    public let kind: LogFacetFieldKind
    public let matchingLogs: Int64
    public let values: [LogFacetValue]
    public let valuesTruncated: Bool

    public init(
        field: LogPredicateField,
        matchingLogs: Int64,
        values: [LogFacetValue],
        valuesTruncated: Bool = false
    ) {
        self.field = field
        self.key = field.bareKey
        self.kind = field.kind
        self.matchingLogs = matchingLogs
        self.values = values
        self.valuesTruncated = valuesTruncated
    }

    public init(
        key: String,
        kind: LogFacetFieldKind,
        matchingLogs: Int64,
        values: [LogFacetValue],
        valuesTruncated: Bool = false
    ) {
        let resolvedField: LogPredicateField
        switch kind {
        case .promoted:
            if let promoted = LogPromotedField(rawValue: key) {
                resolvedField = .promoted(promoted)
            } else {
                resolvedField = .attribute(key)
            }
        case .attribute:
            resolvedField = .attribute(key)
        }
        self.field = resolvedField
        self.key = key
        self.kind = kind
        self.matchingLogs = matchingLogs
        self.values = values
        self.valuesTruncated = valuesTruncated
    }
}

/// Contextual log facet discovery payload returned by `GET /v1/logs/facets`.
public struct LogFacetsResult: Sendable, Hashable {
    public let from: Date
    public let to: Date
    public let matchingLogs: Int64
    public let fields: [LogFacetField]
    public let fieldsTruncated: Bool

    public init(
        from: Date,
        to: Date,
        matchingLogs: Int64,
        fields: [LogFacetField],
        fieldsTruncated: Bool = false
    ) {
        self.from = from
        self.to = to
        self.matchingLogs = matchingLogs
        self.fields = fields
        self.fieldsTruncated = fieldsTruncated
    }

    /// Promoted fields in server-returned order.
    public var promotedFields: [LogFacetField] {
        fields.filter { $0.kind == .promoted }
    }

    /// Discovered attribute fields in server-returned order.
    public var attributeFields: [LogFacetField] {
        fields.filter { $0.kind == .attribute }
    }

    /// Looks up a discovered field by canonical ``LogPredicateField`` identity.
    public func field(for target: LogPredicateField) -> LogFacetField? {
        fields.first(where: { $0.field == target })
    }
}

/// Domain-level query specification for contextual facet discovery (`GET /v1/logs/facets`).
public struct LogFacetQuery: Sendable, Hashable {
    public let logQuery: LogQuery
    public let fieldLimit: Int?
    public let valueLimit: Int?

    public init(
        logQuery: LogQuery = LogQuery(),
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil
    ) {
        self.logQuery = logQuery
        self.fieldLimit = fieldLimit
        self.valueLimit = valueLimit
    }

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        predicates: [LogPredicate] = [],
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil
    ) {
        self.logQuery = LogQuery(
            project: project,
            timeRange: timeRange,
            search: search,
            levels: levels,
            predicates: predicates
        )
        self.fieldLimit = fieldLimit
        self.valueLimit = valueLimit
    }
}
