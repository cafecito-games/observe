// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Validation failure surfaced before sending an invalid trace summary or trace facet query.
public enum TraceQueryValidationError: Error, Sendable, Hashable, LocalizedError {
    case emptyService
    case emptyOperation
    case invalidMinimumDuration(Double)
    case invalidMaximumDuration(Double)
    case invertedDurationRange(minMilliseconds: Double, maxMilliseconds: Double)
    case emptyTagKey
    case invalidTagKey(String)
    case emptyTagValue(key: String)
    case duplicateTagKey(key: String)
    case invalidLimit(Int, maximum: Int)
    case emptyCursor
    case invalidFacetLimit(parameter: String, value: Int, maximum: Int)

    public var errorDescription: String? {
        switch self {
        case .emptyService:
            return "Service filter value must not be empty."
        case .emptyOperation:
            return "Operation filter value must not be empty."
        case .invalidMinimumDuration:
            return "Minimum duration must be a finite non-negative number of milliseconds."
        case .invalidMaximumDuration:
            return "Maximum duration must be a finite non-negative number of milliseconds."
        case .invertedDurationRange(let minMilliseconds, let maxMilliseconds):
            return "Minimum duration (\(minMilliseconds) ms) must not exceed maximum duration (\(maxMilliseconds) ms)."
        case .emptyTagKey:
            return "Tag filter key must not be empty."
        case .invalidTagKey(let key):
            return "Tag filter key '\(key)' must not contain '='."
        case .emptyTagValue(let key):
            return "Tag filter value for '\(key)' must not be empty."
        case .duplicateTagKey(let key):
            return "Conflicting duplicate tag filter for key '\(key)'."
        case .invalidLimit(let value, let maximum):
            return "Trace page limit \(value) must be between 0 and \(maximum)."
        case .emptyCursor:
            return "Pagination cursor must not be empty when provided."
        case .invalidFacetLimit(let parameter, let value, let maximum):
            return "Facet parameter '\(parameter)' (\(value)) must be between 0 and \(maximum)."
        }
    }
}

/// Canonical wire-ready trace filter and query parameters shared by `GET /v1/traces` and
/// `GET /v1/traces/facets` so list queries and contextual facet requests always encode
/// identical predicates.
public struct TraceCanonicalQueryParameters: Sendable, Hashable {
    public let project: String?
    public let from: Date?
    public let to: Date?
    public let queryText: String?
    public let services: [String]
    public let environment: String?
    public let release: String?
    public let operations: [String]
    public let serverID: String?
    public let errorsOnly: Bool?
    public let minimumDurationMilliseconds: Double?
    public let maximumDurationMilliseconds: Double?
    public let tags: [String]
    public let limit: Int?
    public let cursor: String?
    public let fieldLimit: Int?
    public let valueLimit: Int?
    public let allowPartial: Bool?

    public init(
        project: String? = nil,
        from: Date? = nil,
        to: Date? = nil,
        queryText: String? = nil,
        services: [String] = [],
        environment: String? = nil,
        release: String? = nil,
        operations: [String] = [],
        serverID: String? = nil,
        errorsOnly: Bool? = nil,
        minimumDurationMilliseconds: Double? = nil,
        maximumDurationMilliseconds: Double? = nil,
        tags: [String] = [],
        limit: Int? = nil,
        cursor: String? = nil,
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil,
        allowPartial: Bool? = nil
    ) {
        self.project = project
        self.from = from
        self.to = to
        self.queryText = queryText
        self.services = services
        self.environment = environment
        self.release = release
        self.operations = operations
        self.serverID = serverID
        self.errorsOnly = errorsOnly
        self.minimumDurationMilliseconds = minimumDurationMilliseconds
        self.maximumDurationMilliseconds = maximumDurationMilliseconds
        self.tags = tags
        self.limit = limit
        self.cursor = cursor
        self.fieldLimit = fieldLimit
        self.valueLimit = valueLimit
        self.allowPartial = allowPartial
    }
}

/// Single authoritative query encoder and validator projecting ``TraceSummaryQuery`` and
/// ``TraceFacetQuery`` into OpenAPI wire parameters.
public enum TraceQueryEncoder: Sendable {
    /// Maximum trace summaries per page accepted by `GET /v1/traces`.
    public static let maxPageLimit = 200
    /// Maximum facet fields accepted by `GET /v1/traces/facets`.
    public static let maxFacetFieldLimit = 100
    /// Maximum facet values per field accepted by `GET /v1/traces/facets`.
    public static let maxFacetValueLimit = 100

    /// Validates `filter` fail-closed against the server's query contract.
    public static func validate(_ filter: TraceSummaryFilter) -> TraceQueryValidationError? {
        if filter.services.contains(where: { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) {
            return .emptyService
        }
        if filter.operations.contains(where: { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) {
            return .emptyOperation
        }
        if let durationError = validateDurations(
            minMilliseconds: filter.minimumDurationMilliseconds,
            maxMilliseconds: filter.maximumDurationMilliseconds
        ) {
            return durationError
        }
        return validateTags(filter.tags)
    }

    /// Validates `query` fail-closed including page limit and opaque cursor constraints.
    public static func validate(_ query: TraceSummaryQuery) -> TraceQueryValidationError? {
        if let filterError = validate(query.filter) {
            return filterError
        }
        if let limit = query.limit, limit < 0 || limit > maxPageLimit {
            return .invalidLimit(limit, maximum: maxPageLimit)
        }
        if let cursor = query.cursor, cursor.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return .emptyCursor
        }
        return nil
    }

    /// Validates `query` fail-closed including facet field/value limits.
    public static func validate(_ query: TraceFacetQuery) -> TraceQueryValidationError? {
        if let filterError = validate(query.filter) {
            return filterError
        }
        if let fieldLimit = query.fieldLimit, fieldLimit < 0 || fieldLimit > maxFacetFieldLimit {
            return .invalidFacetLimit(
                parameter: "field_limit",
                value: fieldLimit,
                maximum: maxFacetFieldLimit
            )
        }
        if let valueLimit = query.valueLimit, valueLimit < 0 || valueLimit > maxFacetValueLimit {
            return .invalidFacetLimit(
                parameter: "value_limit",
                value: valueLimit,
                maximum: maxFacetValueLimit
            )
        }
        return nil
    }

    /// Validates and projects `query` into deterministic canonical wire parameters.
    public static func encodeValidated(
        _ query: TraceSummaryQuery,
        now: Date = Date()
    ) throws -> TraceCanonicalQueryParameters {
        if let validationError = validate(query) {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: validationError.localizedDescription
            )
        }
        return encode(
            filter: query.filter,
            now: now,
            options: EncodingOptions(
                limit: query.limit.flatMap { $0 > 0 ? $0 : nil },
                cursor: query.cursor,
                allowPartial: query.allowPartial ? true : nil
            )
        )
    }

    /// Validates and projects `query` into deterministic canonical wire parameters.
    public static func encodeValidated(
        _ query: TraceFacetQuery,
        now: Date = Date()
    ) throws -> TraceCanonicalQueryParameters {
        if let validationError = validate(query) {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: validationError.localizedDescription
            )
        }
        return encode(
            filter: query.filter,
            now: now,
            options: EncodingOptions(
                fieldLimit: query.fieldLimit.flatMap { $0 > 0 ? $0 : nil },
                valueLimit: query.valueLimit.flatMap { $0 > 0 ? $0 : nil },
                allowPartial: query.allowPartial ? true : nil
            )
        )
    }

    internal static func makeQueryTracesInput(
        _ query: TraceSummaryQuery,
        now: Date
    ) throws -> Operations.queryTraces.Input.Query {
        let encoded = try encodeValidated(query, now: now)
        return Operations.queryTraces.Input.Query(
            project: encoded.project,
            from: encoded.from,
            to: encoded.to,
            q: encoded.queryText,
            service: encoded.services.isEmpty ? nil : encoded.services,
            env: encoded.environment,
            environment: nil,
            release: encoded.release,
            op: encoded.operations.isEmpty ? nil : encoded.operations,
            server_id: encoded.serverID,
            errors_only: encoded.errorsOnly,
            min_ms: encoded.minimumDurationMilliseconds,
            max_ms: encoded.maximumDurationMilliseconds,
            tag: encoded.tags.isEmpty ? nil : encoded.tags,
            limit: encoded.limit.map(Int64.init),
            cursor: encoded.cursor,
            allow_partial: encoded.allowPartial
        )
    }

    internal static func makeQueryTraceFacetsInput(
        _ query: TraceFacetQuery,
        now: Date
    ) throws -> Operations.queryTraceFacets.Input.Query {
        let encoded = try encodeValidated(query, now: now)
        return Operations.queryTraceFacets.Input.Query(
            project: encoded.project,
            from: encoded.from,
            to: encoded.to,
            q: encoded.queryText,
            service: encoded.services.isEmpty ? nil : encoded.services,
            env: encoded.environment,
            environment: nil,
            release: encoded.release,
            op: encoded.operations.isEmpty ? nil : encoded.operations,
            server_id: encoded.serverID,
            errors_only: encoded.errorsOnly,
            min_ms: encoded.minimumDurationMilliseconds,
            max_ms: encoded.maximumDurationMilliseconds,
            tag: encoded.tags.isEmpty ? nil : encoded.tags,
            field_limit: encoded.fieldLimit.map(Int64.init),
            value_limit: encoded.valueLimit.map(Int64.init),
            allow_partial: encoded.allowPartial
        )
    }

    private struct EncodingOptions {
        var limit: Int?
        var cursor: String?
        var fieldLimit: Int?
        var valueLimit: Int?
        var allowPartial: Bool?
    }

    private static func encode(
        filter: TraceSummaryFilter,
        now: Date,
        options: EncodingOptions
    ) -> TraceCanonicalQueryParameters {
        let window = filter.timeRange?.queryParameters(now: now)
        let sortedTags = filter.tags.sorted().map(\.wireValue)
        return TraceCanonicalQueryParameters(
            project: filter.project,
            from: window?.from,
            to: window?.to,
            queryText: filter.queryText,
            services: filter.services,
            environment: filter.environment,
            release: filter.release,
            operations: filter.operations,
            serverID: filter.serverID,
            errorsOnly: filter.errorsOnly ? true : nil,
            minimumDurationMilliseconds: filter.minimumDurationMilliseconds,
            maximumDurationMilliseconds: filter.maximumDurationMilliseconds,
            tags: sortedTags,
            limit: options.limit,
            cursor: options.cursor,
            fieldLimit: options.fieldLimit,
            valueLimit: options.valueLimit,
            allowPartial: options.allowPartial
        )
    }

    private static func validateDurations(
        minMilliseconds: Double?,
        maxMilliseconds: Double?
    ) -> TraceQueryValidationError? {
        if let minMilliseconds {
            guard minMilliseconds.isFinite, minMilliseconds >= 0 else {
                return .invalidMinimumDuration(minMilliseconds)
            }
        }
        if let maxMilliseconds {
            guard maxMilliseconds.isFinite, maxMilliseconds >= 0 else {
                return .invalidMaximumDuration(maxMilliseconds)
            }
        }
        if let minMilliseconds, let maxMilliseconds, minMilliseconds > maxMilliseconds {
            return .invertedDurationRange(minMilliseconds: minMilliseconds, maxMilliseconds: maxMilliseconds)
        }
        return nil
    }

    private static func validateTags(_ tags: [TraceTagPredicate]) -> TraceQueryValidationError? {
        var valuesByKey: [String: String] = [:]
        valuesByKey.reserveCapacity(tags.count)
        for tag in tags {
            if tag.key.isEmpty {
                return .emptyTagKey
            }
            if tag.key.contains("=") {
                return .invalidTagKey(tag.key)
            }
            if tag.value.isEmpty {
                return .emptyTagValue(key: tag.key)
            }
            if let existing = valuesByKey[tag.key], existing != tag.value {
                return .duplicateTagKey(key: tag.key)
            }
            valuesByKey[tag.key] = tag.value
        }
        return nil
    }
}
