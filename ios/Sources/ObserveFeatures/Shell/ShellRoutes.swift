// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Typed filter scope handed to the Logs stack when drilling down from an alert, issue, or trace.
public struct LogScope: Hashable, Sendable {
    public let timeRange: TimeRange
    public let project: String?
    public let query: String?
    public let levels: [LogLevel]
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let attributes: [String: String]
    public let traceID: String?
    public let issueGroupID: String?

    public init(
        timeRange: TimeRange,
        project: String? = nil,
        query: String? = nil,
        levels: [LogLevel] = [],
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        attributes: [String: String] = [:],
        traceID: String? = nil,
        issueGroupID: String? = nil
    ) {
        self.timeRange = timeRange
        self.project = project
        self.query = query
        self.levels = levels
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.attributes = attributes
        self.traceID = traceID
        self.issueGroupID = issueGroupID
    }

    /// Converts this navigation scope into an Observe Query API ``LogQuery``.
    public func toLogQuery(limit: Int? = nil) -> LogQuery {
        LogQuery(
            project: project,
            timeRange: timeRange,
            search: query,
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

/// Typed query scope handed to the Metrics explorer when drilling down from a dashboard widget.
public struct MetricScope: Hashable, Sendable {
    public let project: String?
    public let metricName: String?
    public let timeRange: TimeRange
    public let aggregations: [MetricAggregation]
    public let groupBy: [String]
    public let whereFilters: [String: String]
    public let topK: Int?
    public let stepOverride: TimeInterval?

    public init(
        project: String? = nil,
        metricName: String? = nil,
        timeRange: TimeRange,
        aggregations: [MetricAggregation] = [],
        groupBy: [String] = [],
        whereFilters: [String: String] = [:],
        topK: Int? = nil,
        stepOverride: TimeInterval? = nil
    ) {
        self.project = Self.normalizedOptionalString(project)
        self.metricName = Self.normalizedOptionalString(metricName)
        self.timeRange = timeRange
        self.aggregations = Self.deduplicated(aggregations)
        self.groupBy = Self.deduplicatedStrings(groupBy)
        self.whereFilters = Self.normalizedWhereFilters(whereFilters)
        self.topK = topK.flatMap { $0 > 0 ? $0 : nil }
        if let stepOverride, stepOverride.isFinite, stepOverride > 0 {
            self.stepOverride = max(stepOverride, TimeRange.minimumStep)
        } else {
            self.stepOverride = nil
        }
    }

    /// Converts this navigation scope into a canonical ``MetricExplorerQuery`` for the Metrics explorer.
    public func toExplorerQuery() -> MetricExplorerQuery {
        MetricExplorerQuery(
            project: project,
            metricName: metricName ?? "",
            aggregations: aggregations.isEmpty ? [.avg] : aggregations,
            groupBy: groupBy,
            whereFilters: whereFilters,
            topK: topK,
            timeRange: timeRange,
            stepOverride: stepOverride
        )
    }

    private static func normalizedOptionalString(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
            !trimmed.isEmpty
        else {
            return nil
        }
        return trimmed
    }

    private static func deduplicated(_ items: [MetricAggregation]) -> [MetricAggregation] {
        var seen: Set<MetricAggregation> = []
        var result: [MetricAggregation] = []
        for item in items where seen.insert(item).inserted {
            result.append(item)
        }
        return result
    }

    private static func deduplicatedStrings(_ items: [String]) -> [String] {
        var seen: Set<String> = []
        var result: [String] = []
        for rawItem in items {
            let trimmed = rawItem.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                continue
            }
            if seen.insert(trimmed).inserted {
                result.append(trimmed)
            }
        }
        return result
    }

    private static func normalizedWhereFilters(_ filters: [String: String]) -> [String: String] {
        var normalized: [String: String] = [:]
        for (rawKey, rawValue) in filters {
            let key = rawKey.trimmingCharacters(in: .whitespacesAndNewlines)
            let value = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, !value.isEmpty else {
                continue
            }
            normalized[key] = value
        }
        return normalized
    }
}

/// Scoped trace detail context passed when drilling into a trace from a project-scoped surface
/// such as a `service_graph` dashboard widget.
public struct TraceScope: Hashable, Sendable {
    public let traceID: String
    public let projectID: String?
    public let timeRange: TimeRange

    public init(
        traceID: String,
        projectID: String? = nil,
        timeRange: TimeRange
    ) {
        self.traceID = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedProject = projectID?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.projectID = trimmedProject?.isEmpty == false ? trimmedProject : nil
        self.timeRange = timeRange
    }
}

/// Typed navigation destinations inside the **Dashboards** stack.
public enum DashboardRoute: Hashable, Sendable {
    case board(DashboardCatalogID)
    case alertDetail(ruleID: String, timeRange: TimeRange)
    case metricQuery(MetricScope)
}

/// Unified selection identity for the regular-width iPad two-section sidebar (`DASHBOARDS` and `EXPLORE`).
public enum ObserveSidebarSelection: Hashable, Sendable {
    case dashboard(DashboardCatalogID)
    case explore(ObserveTab)
}

/// Typed navigation destinations inside the **Issues** tab stack.
public enum IssuesRoute: Hashable, Sendable {
    case issueDetail(groupID: String, timeRange: TimeRange)
}

/// Typed navigation destinations inside the **Logs** tab stack.
public enum LogsRoute: Hashable, Sendable {
    case scoped(LogScope)
}

/// Typed navigation destinations inside the **Metrics** tab stack.
public enum MetricsRoute: Hashable, Sendable {
    case query(MetricScope)
}

/// Typed navigation destinations inside the **Traces** tab stack.
public enum TracesRoute: Hashable, Sendable {
    case traceDetail(traceID: String, timeRange: TimeRange)
    case scopedTraceDetail(TraceScope)
}
