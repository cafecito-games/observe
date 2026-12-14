// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Aggregated summary of a distributed trace returned by `GET /v1/traces`.
///
/// Unlike ``TransactionRecord``, which represents a single transaction event, a ``TraceSummary``
/// combines all retained transactions for one `traceID` across daily partitions.
public struct TraceSummary: Sendable, Hashable, Identifiable {
    public var id: String {
        traceID
    }

    public let traceID: String
    public let projectID: String?
    public let name: String
    public let startedAt: Date
    public let lastActivityAt: Date
    public let durationMilliseconds: Double
    public let services: [String]
    public let spanCount: Int
    public let transactionCount: Int
    public let errorCount: Int
    public let environment: String?
    public let release: String?

    /// Whole-trace elapsed duration in seconds.
    public var duration: TimeInterval {
        durationMilliseconds / 1_000
    }

    /// Whether any retained transaction or child span in the trace recorded an error status.
    public var hasError: Bool {
        errorCount > 0
    }

    public init(
        traceID: String,
        projectID: String? = nil,
        name: String,
        startedAt: Date,
        lastActivityAt: Date,
        durationMilliseconds: Double,
        services: [String] = [],
        spanCount: Int,
        transactionCount: Int,
        errorCount: Int,
        environment: String? = nil,
        release: String? = nil
    ) {
        self.traceID = traceID
        self.projectID = projectID
        self.name = name
        self.startedAt = startedAt
        self.lastActivityAt = lastActivityAt
        self.durationMilliseconds = durationMilliseconds
        self.services = services
        self.spanCount = spanCount
        self.transactionCount = transactionCount
        self.errorCount = errorCount
        self.environment = environment
        self.release = release
    }
}

/// Exact `key=value` transaction tag filter predicate used by `GET /v1/traces` and
/// `GET /v1/traces/facets`.
public struct TraceTagPredicate: Sendable, Hashable, Comparable, Identifiable {
    public var id: String {
        "\(key)=\(value)"
    }

    public let key: String
    public let value: String

    /// Canonical wire spelling (`key=value`) sent in repeated `tag` query parameters.
    public var wireValue: String {
        "\(key)=\(value)"
    }

    public init(key: String, value: String) {
        self.key = key.trimmingCharacters(in: .whitespacesAndNewlines)
        self.value = value.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public static func < (lhs: TraceTagPredicate, rhs: TraceTagPredicate) -> Bool {
        if lhs.key != rhs.key {
            return lhs.key < rhs.key
        }
        return lhs.value < rhs.value
    }
}

/// Canonical server-side filter specification shared by ``TraceSummaryQuery`` and
/// ``TraceFacetQuery``.
///
/// Multi-valued fields (`services`, `operations`, `tags`) are deterministically sorted and exact
/// duplicates collapsed so equivalent filters always share identical `Hashable` cache keys
/// independent of input order. Invalid values (such as empty entries or conflicting duplicate tag
/// keys) are preserved so ``TraceQueryEncoder`` fails closed before transport.
public struct TraceSummaryFilter: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let queryText: String?
    public let services: [String]
    public let environment: String?
    public let release: String?
    public let operations: [String]
    public let serverID: String?
    public let errorsOnly: Bool
    public let minimumDurationMilliseconds: Double?
    public let maximumDurationMilliseconds: Double?
    public let tags: [TraceTagPredicate]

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
        tags: [TraceTagPredicate] = []
    ) {
        self.project = Self.optionalTrimmed(project)
        self.timeRange = timeRange
        self.queryText = Self.optionalTrimmed(queryText)
        self.services = Self.canonicalizeValues(services)
        self.environment = Self.optionalTrimmed(environment)
        self.release = Self.optionalTrimmed(release)
        self.operations = Self.canonicalizeValues(operations)
        self.serverID = Self.optionalTrimmed(serverID)
        self.errorsOnly = errorsOnly
        self.minimumDurationMilliseconds = minimumDurationMilliseconds
        self.maximumDurationMilliseconds = maximumDurationMilliseconds
        self.tags = Self.canonicalizeTags(tags)
    }

    private static func optionalTrimmed(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    private static func canonicalizeValues(_ rawValues: [String]) -> [String] {
        guard !rawValues.isEmpty else {
            return []
        }
        var seen: Set<String> = []
        var canonical: [String] = []
        canonical.reserveCapacity(rawValues.count)
        for value in rawValues {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            if seen.insert(trimmed).inserted {
                canonical.append(trimmed)
            }
        }
        return canonical.sorted()
    }

    private static func canonicalizeTags(_ rawTags: [TraceTagPredicate]) -> [TraceTagPredicate] {
        guard !rawTags.isEmpty else {
            return []
        }
        var seen: Set<TraceTagPredicate> = []
        var canonical: [TraceTagPredicate] = []
        canonical.reserveCapacity(rawTags.count)
        for tag in rawTags where seen.insert(tag).inserted {
            canonical.append(tag)
        }
        return canonical.sorted()
    }
}

/// Domain-level query specification for paginated trace summaries (`GET /v1/traces`).
public struct TraceSummaryQuery: Sendable, Hashable {
    public let filter: TraceSummaryFilter
    public let limit: Int?
    /// Opaque server continuation cursor returned by a previous ``TracePage``.
    ///
    /// Clients pass this string verbatim without parsing or synthesizing its contents.
    public let cursor: String?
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
        limit: Int? = nil,
        cursor: String? = nil,
        allowPartial: Bool = false
    ) {
        self.filter = filter
        self.limit = limit
        self.cursor = cursor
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
        limit: Int? = nil,
        cursor: String? = nil,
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
        self.limit = limit
        self.cursor = cursor
        self.allowPartial = allowPartial
    }

    /// Returns a copy of this query using `nextCursor` as its opaque continuation token while
    /// preserving ``filter``, ``limit``, and ``allowPartial``.
    public func withCursor(_ nextCursor: String?) -> TraceSummaryQuery {
        TraceSummaryQuery(
            filter: filter,
            limit: limit,
            cursor: nextCursor,
            allowPartial: allowPartial
        )
    }
}

/// Single keyset-paginated page of distributed trace summaries returned by `GET /v1/traces`.
public struct TracePage: Sendable, Hashable {
    public let traces: [TraceSummary]
    /// Opaque continuation token returned by the server when ``hasMore`` is `true`.
    public let nextCursor: String?
    public let hasMore: Bool
    /// Exact search coverage metadata returned when opted into `allow_partial=true`, or `nil`
    /// when omitted by a strict response or legacy server.
    public let coverage: TraceQueryCoverage?

    public init(
        traces: [TraceSummary],
        nextCursor: String? = nil,
        hasMore: Bool,
        coverage: TraceQueryCoverage? = nil
    ) {
        self.traces = traces
        self.nextCursor = nextCursor
        self.hasMore = hasMore
        self.coverage = coverage
    }
}
