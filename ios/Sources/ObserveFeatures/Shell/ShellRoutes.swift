// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Typed filter scope handed to the Logs stack when drilling down from an alert, issue, or trace.
public struct LogScope: Hashable, Sendable {
    public let timeRange: TimeRange
    public let query: String?
    public let levels: [LogLevel]
    public let service: String?
    public let environment: String?
    public let attributes: [String: String]
    public let traceID: String?
    public let issueGroupID: String?

    public init(
        timeRange: TimeRange,
        query: String? = nil,
        levels: [LogLevel] = [],
        service: String? = nil,
        environment: String? = nil,
        attributes: [String: String] = [:],
        traceID: String? = nil,
        issueGroupID: String? = nil
    ) {
        self.timeRange = timeRange
        self.query = query
        self.levels = levels
        self.service = service
        self.environment = environment
        self.attributes = attributes
        self.traceID = traceID
        self.issueGroupID = issueGroupID
    }

    /// Converts this navigation scope into an Observe Query API ``LogQuery``.
    public func toLogQuery(limit: Int? = nil) -> LogQuery {
        LogQuery(
            timeRange: timeRange,
            search: query,
            levels: levels,
            service: service,
            environment: environment,
            traceID: traceID,
            attributes: attributes,
            limit: limit
        )
    }
}

/// Typed navigation destinations inside the **Dashboards** stack.
public enum DashboardRoute: Hashable, Sendable {
    case board(DashboardCatalogID)
    case alertDetail(ruleID: String, timeRange: TimeRange)
    case metricQuery(metricName: String?, timeRange: TimeRange)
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
    case query(metricName: String?, timeRange: TimeRange)
}

/// Typed navigation destinations inside the **Traces** tab stack.
public enum TracesRoute: Hashable, Sendable {
    case traceDetail(traceID: String, timeRange: TimeRange)
}
