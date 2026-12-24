// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical key-value filter pair stored in sorted arrays so dictionary order never affects key equality.
public struct DashboardCanonicalFilter: Sendable, Hashable, Comparable {
    public let key: String
    public let value: String

    public init(key: String, value: String) {
        self.key = key
        self.value = value
    }

    public static func < (lhs: DashboardCanonicalFilter, rhs: DashboardCanonicalFilter) -> Bool {
        if lhs.key != rhs.key {
            return lhs.key < rhs.key
        }
        return lhs.value < rhs.value
    }

    internal static func dictionary(from filters: [DashboardCanonicalFilter]) -> [String: String] {
        var result: [String: String] = [:]
        result.reserveCapacity(filters.count)
        for filter in filters {
            result[filter.key] = filter.value
        }
        return result
    }
}

/// Resolved absolute time window anchored to a single compile-time instant.
public struct DashboardAbsoluteWindow: Sendable, Hashable {
    public let from: Date
    public let to: Date

    /// Window span in seconds (`to - from`).
    public var duration: TimeInterval {
        to.timeIntervalSince(from)
    }

    /// ObserveKit ``TimeRange`` anchored at the exact resolved endpoints.
    public var timeRange: TimeRange {
        .absolute(from: from, to: to)
    }

    /// Immediately preceding equal-duration window (`[from - duration, from]`).
    public var previousWindow: DashboardAbsoluteWindow {
        DashboardAbsoluteWindow(from: from.addingTimeInterval(-duration), to: from)
    }

    /// Equal-duration window shifted by `offset` seconds (`[from + offset, to + offset]`).
    public func shifted(by offset: TimeInterval) -> DashboardAbsoluteWindow {
        DashboardAbsoluteWindow(
            from: from.addingTimeInterval(offset),
            to: to.addingTimeInterval(offset)
        )
    }

    /// Returns an equal-duration window shifted backward by `offset` seconds.
    /// When `offset == duration`, returns ``previousWindow`` directly so adjacent windows deduplicate identically.
    public func shiftedBack(by offset: TimeInterval) -> DashboardAbsoluteWindow {
        if offset == duration {
            return previousWindow
        }
        return DashboardAbsoluteWindow(
            from: from.addingTimeInterval(-offset),
            to: to.addingTimeInterval(-offset)
        )
    }

    public init(from: Date, to: Date) {
        self.from = from
        self.to = to
    }
}

/// Canonical request identity for `GET /v1/metrics/query`.
public struct CanonicalMetricRequest: Sendable, Hashable {
    public let project: String?
    public let name: String
    public let window: DashboardAbsoluteWindow
    public let step: TimeInterval
    public let aggregations: [MetricAggregation]
    public let whereFilters: [DashboardCanonicalFilter]
    public let groupBy: [String]
    public let top: Int?

    public init(
        project: String?,
        name: String,
        window: DashboardAbsoluteWindow,
        step: TimeInterval,
        aggregations: [MetricAggregation],
        whereFilters: [DashboardCanonicalFilter],
        groupBy: [String],
        top: Int?
    ) {
        self.project = project
        self.name = name
        self.window = window
        self.step = step == 0 ? 0 : step
        self.aggregations = Self.canonicalAggregations(aggregations)
        self.whereFilters = whereFilters.sorted()
        self.groupBy = Array(Set(groupBy)).sorted()
        self.top = top.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``MetricQuery`` ready for `MetricService.fetchMetrics(_:)`.
    public var metricQuery: MetricQuery {
        MetricQuery(
            project: project,
            name: name,
            timeRange: window.timeRange,
            step: step,
            aggregations: aggregations,
            whereFilters: DashboardCanonicalFilter.dictionary(from: whereFilters),
            groupBy: groupBy,
            top: top
        )
    }

    /// Returns a request with identical parameters over the immediately preceding equal-duration window.
    public var previousWindowRequest: CanonicalMetricRequest {
        shiftedBack(by: window.duration)
    }

    /// Returns a request with identical parameters over a window shifted backward by `offset` seconds.
    public func shiftedBack(by offset: TimeInterval) -> CanonicalMetricRequest {
        CanonicalMetricRequest(
            project: project,
            name: name,
            window: window.shiftedBack(by: offset),
            step: step,
            aggregations: aggregations,
            whereFilters: whereFilters,
            groupBy: groupBy,
            top: top
        )
    }

    /// Returns a request with identical parameters over an equal-duration window shifted by `offset` seconds.
    public func shiftedRequest(by offset: TimeInterval) -> CanonicalMetricRequest {
        CanonicalMetricRequest(
            project: project,
            name: name,
            window: window.shifted(by: offset),
            step: step,
            aggregations: aggregations,
            whereFilters: whereFilters,
            groupBy: groupBy,
            top: top
        )
    }

    internal static func canonicalAggregations(_ raw: [MetricAggregation]) -> [MetricAggregation] {
        let effective = raw.isEmpty ? [MetricAggregation.avg] : raw
        let orderLookup = Dictionary(
            uniqueKeysWithValues: MetricAggregation.allCases.enumerated().map { ($1, $0) }
        )
        return Array(Set(effective)).sorted { lhs, rhs in
            (orderLookup[lhs] ?? Int.max) < (orderLookup[rhs] ?? Int.max)
        }
    }
}

/// Canonical request identity for unary `GET /v1/logs` queries.
public struct CanonicalLogRequest: Sendable, Hashable {
    public let project: String?
    public let window: DashboardAbsoluteWindow
    public let search: String?
    public let levels: [LogLevel]
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let traceID: String?
    public let attributes: [DashboardCanonicalFilter]
    public let limit: Int?

    public init(
        project: String?,
        window: DashboardAbsoluteWindow,
        search: String?,
        levels: [LogLevel],
        service: String?,
        serverID: String?,
        environment: String?,
        release: String?,
        traceID: String?,
        attributes: [DashboardCanonicalFilter],
        limit: Int?
    ) {
        self.project = project
        self.window = window
        self.search = search
        self.levels = Array(Set(levels)).sorted()
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.traceID = traceID
        self.attributes = attributes.sorted()
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``LogQuery`` ready for `LogService.fetchLogs(_:)`.
    public var logQuery: LogQuery {
        LogQuery(
            project: project,
            timeRange: window.timeRange,
            search: search,
            levels: levels,
            service: service,
            serverID: serverID,
            environment: environment,
            release: release,
            traceID: traceID,
            attributes: DashboardCanonicalFilter.dictionary(from: attributes),
            limit: limit,
            cursor: nil
        )
    }

    /// Returns a request with identical parameters over the immediately preceding equal-duration window.
    public var previousWindowRequest: CanonicalLogRequest {
        shiftedBack(by: window.duration)
    }

    /// Returns a request with identical parameters over a window shifted backward by `offset` seconds.
    public func shiftedBack(by offset: TimeInterval) -> CanonicalLogRequest {
        CanonicalLogRequest(
            project: project,
            window: window.shiftedBack(by: offset),
            search: search,
            levels: levels,
            service: service,
            serverID: serverID,
            environment: environment,
            release: release,
            traceID: traceID,
            attributes: attributes,
            limit: limit
        )
    }

    /// Returns a request with identical parameters over an equal-duration window shifted by `offset` seconds.
    public func shiftedRequest(by offset: TimeInterval) -> CanonicalLogRequest {
        CanonicalLogRequest(
            project: project,
            window: window.shifted(by: offset),
            search: search,
            levels: levels,
            service: service,
            serverID: serverID,
            environment: environment,
            release: release,
            traceID: traceID,
            attributes: attributes,
            limit: limit
        )
    }
}

/// Canonical request identity for live SSE `GET /v1/logs/tail` subscriptions.
public struct CanonicalLogStreamRequest: Sendable, Hashable {
    /// Default bounded client buffer size when `limit` is omitted.
    public static let defaultBufferLimit = 100

    public let project: String?
    public let search: String?
    public let levels: [LogLevel]
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let traceID: String?
    public let attributes: [DashboardCanonicalFilter]
    public let limit: Int?

    public init(
        project: String?,
        search: String?,
        levels: [LogLevel],
        service: String?,
        serverID: String?,
        environment: String?,
        release: String?,
        traceID: String?,
        attributes: [DashboardCanonicalFilter],
        limit: Int?
    ) {
        self.project = project
        self.search = search
        self.levels = Array(Set(levels)).sorted()
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.traceID = traceID
        self.attributes = attributes.sorted()
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``LogQuery`` ready for `LogService.tailLogs(_:)` (intentionally omits `timeRange`
    /// so Observe's live tail does not discard newly arriving logs).
    public var logQuery: LogQuery {
        LogQuery(
            project: project,
            timeRange: nil,
            search: search,
            levels: levels,
            service: service,
            serverID: serverID,
            environment: environment,
            release: release,
            traceID: traceID,
            attributes: DashboardCanonicalFilter.dictionary(from: attributes),
            limit: limit,
            cursor: nil
        )
    }

    /// Effective bounded newest-first client buffer size (`min(limit ?? 100, 1_000)`).
    public var effectiveBufferLimit: Int {
        min(limit ?? Self.defaultBufferLimit, ObserveClient.defaultTailBufferLimit)
    }
}
