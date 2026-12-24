// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Canonical wire-ready log query parameters shared by `GET /v1/logs`, `GET /v1/logs/facets`,
/// and `GET /v1/logs/tail` so paginated reads, facet discovery, and live SSE tailing always
/// execute byte-for-byte equivalent predicates.
public struct LogCanonicalQueryParameters: Sendable, Hashable {
    public let project: String?
    public let from: Date?
    public let to: Date?
    public let search: String?
    public let levels: [LogLevel]
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let traceID: String?
    public let attributes: [String]
    public let negated: [String]
    public let exists: [String]
    public let limit: Int?
    public let cursor: String?

    public init(
        project: String? = nil,
        from: Date? = nil,
        to: Date? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        traceID: String? = nil,
        attributes: [String] = [],
        negated: [String] = [],
        exists: [String] = [],
        limit: Int? = nil,
        cursor: String? = nil
    ) {
        self.project = project
        self.from = from
        self.to = to
        self.search = search
        self.levels = levels
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.traceID = traceID
        self.attributes = attributes
        self.negated = negated
        self.exists = exists
        self.limit = limit
        self.cursor = cursor
    }
}

/// Single authoritative query encoder projecting ``LogQuery`` into wire parameters for both
/// generated OpenAPI endpoints (`queryLogs`, `queryLogFacets`) and hand-written SSE streaming
/// (`LogTailQueryEncoder`).
public enum LogQueryEncoder: Sendable {
    /// Validates and projects `query` into deterministic canonical wire parameters.
    ///
    /// Fails closed with ``ObserveError/badRequest(statusCode:message:)`` if any predicate is
    /// malformed, duplicated, or exceeds server limits.
    public static func encodeValidated(
        _ query: LogQuery,
        now: Date = Date(),
        includeRelativeUpperBound: Bool = true
    ) throws -> LogCanonicalQueryParameters {
        if let validationError = validatePredicates(query.predicates) {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: validationError.localizedDescription
            )
        }
        if let cursor = query.cursor, cursor.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "Pagination cursor must not be empty when provided."
            )
        }
        return encode(
            query,
            now: now,
            includeRelativeUpperBound: includeRelativeUpperBound
        )
    }

    /// Validates an array of predicates for count, uniqueness, and individual contract conformance.
    public static func validatePredicates(_ predicates: [LogPredicate]) -> LogPredicateValidationError? {
        if predicates.count > LogGlob.maxPredicateCount {
            return .tooManyPredicates(maxCount: LogGlob.maxPredicateCount)
        }
        var seenFields: Set<LogPredicateField> = []
        for predicate in predicates {
            if !seenFields.insert(predicate.field).inserted {
                return .duplicateField(field: predicate.field.displayKey)
            }
            if let error = predicate.validationError() {
                return error
            }
        }
        return nil
    }

    private struct EncodedPredicateFields {
        var service: String?
        var serverID: String?
        var environment: String?
        var release: String?
        var traceID: String?
        var attributes: [String] = []
        var negated: [String] = []
        var exists: [String] = []
    }

    /// Projects `query` into deterministic canonical wire parameters.
    public static func encode(
        _ query: LogQuery,
        now: Date = Date(),
        includeRelativeUpperBound: Bool = true
    ) -> LogCanonicalQueryParameters {
        let window = resolveWindow(
            query.timeRange,
            now: now,
            includeRelativeUpperBound: includeRelativeUpperBound
        )
        let encodedPredicates = encodePredicates(query.predicates)

        return LogCanonicalQueryParameters(
            project: trimmedNonEmpty(query.project),
            from: window.from,
            to: window.to,
            search: trimmedNonEmpty(query.search),
            levels: deduplicatedLevels(query.levels),
            service: encodedPredicates.service,
            serverID: encodedPredicates.serverID,
            environment: encodedPredicates.environment,
            release: encodedPredicates.release,
            traceID: encodedPredicates.traceID,
            attributes: encodedPredicates.attributes,
            negated: encodedPredicates.negated,
            exists: encodedPredicates.exists,
            limit: query.limit.flatMap { $0 > 0 ? $0 : nil },
            cursor: nonEmptyCursor(query.cursor)
        )
    }

    private static func resolveWindow(
        _ timeRange: TimeRange?,
        now: Date,
        includeRelativeUpperBound: Bool
    ) -> (from: Date?, to: Date?) {
        guard let timeRange else {
            return (nil, nil)
        }
        let resolved = timeRange.queryParameters(now: now)
        if includeRelativeUpperBound {
            return (resolved.from, resolved.to)
        }
        if case .absolute = timeRange {
            return (resolved.from, resolved.to)
        }
        return (resolved.from, nil)
    }

    private static func deduplicatedLevels(_ levels: [LogLevel]) -> [LogLevel] {
        var result: [LogLevel] = []
        var seen: Set<LogLevel> = []
        for level in levels where seen.insert(level).inserted {
            result.append(level)
        }
        return result
    }

    private static func encodePredicates(_ predicates: [LogPredicate]) -> EncodedPredicateFields {
        var encoded = EncodedPredicateFields()
        for predicate in predicates.sorted() {
            apply(predicate, to: &encoded)
        }
        return encoded
    }

    private static func apply(_ predicate: LogPredicate, to encoded: inout EncodedPredicateFields) {
        switch predicate.operator {
        case .equals, .matches:
            guard let pattern = predicate.wirePattern, !pattern.isEmpty else {
                return
            }
            applyPositive(field: predicate.field, pattern: pattern, to: &encoded)
        case .isNot:
            guard let pattern = predicate.wirePattern, !pattern.isEmpty else {
                return
            }
            encoded.negated.append("\(predicate.field.canonicalKey)=\(pattern)")
        case .exists:
            encoded.exists.append(predicate.field.canonicalKey)
        }
    }

    private static func applyPositive(
        field: LogPredicateField,
        pattern: String,
        to encoded: inout EncodedPredicateFields
    ) {
        switch field {
        case .promoted(.service):
            encoded.service = pattern
        case .promoted(.serverID):
            encoded.serverID = pattern
        case .promoted(.environment):
            encoded.environment = pattern
        case .promoted(.release):
            encoded.release = pattern
        case .promoted(.traceID):
            encoded.traceID = pattern
        case .attribute(let key):
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedKey.isEmpty {
                encoded.attributes.append("\(trimmedKey)=\(pattern)")
            }
        }
    }

    internal static func makeQueryLogsInput(
        _ query: LogQuery,
        now: Date
    ) throws -> Operations.queryLogs.Input.Query {
        let encoded = try encodeValidated(query, now: now, includeRelativeUpperBound: true)
        return makeQueryLogsInput(from: encoded)
    }

    internal static func makeQueryLogsInputUnchecked(
        _ query: LogQuery,
        now: Date
    ) -> Operations.queryLogs.Input.Query {
        let encoded = encode(query, now: now, includeRelativeUpperBound: true)
        return makeQueryLogsInput(from: encoded)
    }

    internal static func makeQueryLogFacetsInput(
        _ query: LogFacetQuery,
        now: Date
    ) throws -> Operations.queryLogFacets.Input.Query {
        let encoded = try encodeValidated(query.logQuery, now: now, includeRelativeUpperBound: true)
        return Operations.queryLogFacets.Input.Query(
            project: encoded.project,
            from: encoded.from,
            to: encoded.to,
            q: encoded.search,
            level: encoded.levels.isEmpty ? nil : encoded.levels.map(\.rawValue),
            service: encoded.service,
            server_id: encoded.serverID,
            env: encoded.environment,
            environment: nil,
            release: encoded.release,
            trace_id: encoded.traceID,
            attr: encoded.attributes.isEmpty ? nil : encoded.attributes,
            not: encoded.negated.isEmpty ? nil : encoded.negated,
            exists: encoded.exists.isEmpty ? nil : encoded.exists,
            field_limit: query.fieldLimit.flatMap { $0 > 0 ? Int64($0) : nil },
            value_limit: query.valueLimit.flatMap { $0 > 0 ? Int64($0) : nil }
        )
    }

    private static func makeQueryLogsInput(
        from encoded: LogCanonicalQueryParameters
    ) -> Operations.queryLogs.Input.Query {
        Operations.queryLogs.Input.Query(
            project: encoded.project,
            from: encoded.from,
            to: encoded.to,
            q: encoded.search,
            level: encoded.levels.isEmpty ? nil : encoded.levels.map(\.rawValue),
            service: encoded.service,
            server_id: encoded.serverID,
            env: encoded.environment,
            environment: nil,
            release: encoded.release,
            trace_id: encoded.traceID,
            attr: encoded.attributes.isEmpty ? nil : encoded.attributes,
            not: encoded.negated.isEmpty ? nil : encoded.negated,
            exists: encoded.exists.isEmpty ? nil : encoded.exists,
            limit: encoded.limit.map(Int64.init),
            cursor: encoded.cursor
        )
    }

    private static func trimmedNonEmpty(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    private static func nonEmptyCursor(_ raw: String?) -> String? {
        guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return nil
        }
        return raw
    }
}
