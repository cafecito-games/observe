// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical request identity for `GET /v1/issues`.
public struct CanonicalIssueRequest: Sendable, Hashable {
    public let project: String?
    public let status: IssueStatus?
    public let level: EventLevel?
    public let service: String?
    public let search: String?
    public let limit: Int?

    public init(
        project: String?,
        status: IssueStatus?,
        level: EventLevel?,
        service: String?,
        search: String?,
        limit: Int?
    ) {
        self.project = project
        self.status = status
        self.level = level
        self.service = service
        self.search = search
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``IssueQuery`` ready for `IssueService.fetchIssues(_:)`.
    public var issueQuery: IssueQuery {
        IssueQuery(
            project: project,
            status: status,
            level: level,
            service: service,
            search: search,
            limit: limit
        )
    }
}

/// Canonical board-level request identity for `GET /v1/alerts`.
///
/// Every `alert_status` and `alert_list` widget on a board shares this single request key and
/// filters the resulting ``AlertsSnapshot`` locally via ``DashboardAlertFilter``.
public struct CanonicalAlertRequest: Sendable, Hashable {
    public init() {}
}

/// Canonical request identity for `GET /v1/transactions`.
public struct CanonicalTransactionRequest: Sendable, Hashable {
    public let project: String?
    public let window: DashboardAbsoluteWindow
    public let operation: String?
    public let name: String?
    public let service: String?
    public let minimumDurationMilliseconds: Double?
    public let limit: Int?

    public init(
        project: String?,
        window: DashboardAbsoluteWindow,
        operation: String?,
        name: String?,
        service: String?,
        minimumDurationMilliseconds: Double?,
        limit: Int?
    ) {
        self.project = project
        self.window = window
        self.operation = operation
        self.name = name
        self.service = service
        if let minimumDurationMilliseconds {
            self.minimumDurationMilliseconds = minimumDurationMilliseconds == 0 ? 0 : minimumDurationMilliseconds
        } else {
            self.minimumDurationMilliseconds = nil
        }
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``TransactionQuery`` ready for `TraceService.fetchTransactions(_:)`.
    public var transactionQuery: TransactionQuery {
        TransactionQuery(
            project: project,
            timeRange: window.timeRange,
            operation: operation,
            name: name,
            service: service,
            serverID: nil,
            minimumDurationMilliseconds: minimumDurationMilliseconds,
            limit: limit
        )
    }
}

/// Canonical request identity for `GET /v1/traces/service-graph`.
public struct CanonicalServiceGraphRequest: Sendable, Hashable {
    public let project: String
    public let window: DashboardAbsoluteWindow
    public let limit: Int?

    public init(
        project: String,
        window: DashboardAbsoluteWindow,
        limit: Int?
    ) {
        self.project = project.trimmingCharacters(in: .whitespacesAndNewlines)
        self.window = window
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// ObserveKit ``ServiceGraphQuery`` ready for `TraceService.fetchServiceGraph(_:)`.
    public var serviceGraphQuery: ServiceGraphQuery {
        ServiceGraphQuery(
            project: project,
            timeRange: window.timeRange,
            limit: limit
        )
    }
}

/// Canonical request identity for `GET /v1/sessions`.
public struct CanonicalSessionRequest: Sendable, Hashable {
    public let project: String?
    public let window: DashboardAbsoluteWindow
    public let release: String?
    public let environment: String?

    public init(
        project: String?,
        window: DashboardAbsoluteWindow,
        release: String?,
        environment: String?
    ) {
        self.project = project
        self.window = window
        self.release = release
        self.environment = environment
    }

    /// ObserveKit ``SessionQuery`` ready for `SessionService.fetchSessions(_:)`.
    public var sessionQuery: SessionQuery {
        SessionQuery(
            project: project,
            timeRange: window.timeRange,
            release: release,
            environment: environment
        )
    }
}

/// Strongly-typed canonical key identifying one deduplicated telemetry operation in a ``DashboardQueryPlan``.
public enum DashboardRequestKey: Sendable, Hashable {
    case metric(CanonicalMetricRequest)
    case metricDistribution(CanonicalMetricDistributionRequest)
    case metricBatch(CanonicalMetricBatchRequest)
    case log(CanonicalLogRequest)
    case logStream(CanonicalLogStreamRequest)
    case issues(CanonicalIssueRequest)
    case alerts(CanonicalAlertRequest)
    case transactions(CanonicalTransactionRequest)
    case serviceGraph(CanonicalServiceGraphRequest)
    case sessions(CanonicalSessionRequest)

    /// Indicates whether this key represents a long-lived SSE stream rather than a unary fetch.
    public var isStream: Bool {
        if case .logStream = self {
            return true
        }
        return false
    }

    /// Optional Stage 2 server capability required by this request key.
    ///
    /// When a request carrying a non-nil feature receives an unsupported-endpoint error
    /// (`404`, `405`, or `501`), ``DashboardStore`` degrades dependent widgets to
    /// `.placeholder(.serverSupportRequired(feature))` without failing the board or triggering
    /// device re-enrolment.
    public var serverSupportFeature: DashboardServerSupportFeature? {
        switch self {
        case .metricDistribution(let request):
            return request.step != nil ? .distributionHeatmap : .histogram
        case .metricBatch:
            return .formula
        case .serviceGraph:
            return .serviceGraph
        case .metric, .log, .logStream, .issues, .alerts, .transactions, .sessions:
            return nil
        }
    }
}

/// Local projection filter applied by `alert_status` and `alert_list` widgets to the shared board-level
/// `fetchAlerts` snapshot.
public struct DashboardAlertFilter: Sendable, Hashable {
    /// Optional alert ruleset name matched by exact `"<ruleset>/"` prefix against `AlertState.ruleID`.
    public let ruleset: String?
    /// Allowed alert statuses in canonical order; empty includes all statuses.
    public let states: [AlertStatus]
    /// Optional maximum number of matching states to retain (`nil` = unlimited).
    public let limit: Int?

    public init(
        ruleset: String? = nil,
        states: [AlertStatus] = [],
        limit: Int? = nil
    ) {
        self.ruleset = ruleset
        self.states = Self.canonicalStates(states)
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// Returns whether `ruleID` belongs to ``ruleset``.
    ///
    /// Matches qualified alert IDs with the exact `"<ruleset>/"` prefix (`server/internal/alerts/ruleset.go`).
    /// An unqualified rule ID never matches a non-nil ruleset filter.
    public func matches(ruleID: String) -> Bool {
        guard let ruleset else {
            return true
        }
        return ruleID.hasPrefix("\(ruleset)/")
    }

    /// Deterministic operational ordering for alert states:
    /// 1. Status: `firing` before `pending` before `ok`.
    /// 2. Severity descending (`critical` > `warning` > `info`).
    /// 3. `since` ascending (longest-standing alert first).
    /// 4. Stable identifier (`id`) ascending.
    public static func compareAlertStates(_ lhs: AlertState, _ rhs: AlertState) -> Bool {
        let lhsRank = statusSortRank(lhs.status)
        let rhsRank = statusSortRank(rhs.status)
        if lhsRank != rhsRank {
            return lhsRank < rhsRank
        }
        if lhs.severity != rhs.severity {
            return lhs.severity > rhs.severity
        }
        if lhs.since != rhs.since {
            return lhs.since < rhs.since
        }
        return lhs.id < rhs.id
    }

    /// Filters, deterministically sorts, and caps `snapshot.states` using ``ruleset``, ``states``,
    /// and ``limit``.
    public func filterStates(from snapshot: AlertsSnapshot) -> [AlertState] {
        let allowedStates = Set(states)
        var filtered = snapshot.states.filter { alertState in
            guard matches(ruleID: alertState.ruleID) else {
                return false
            }
            if !allowedStates.isEmpty {
                return allowedStates.contains(alertState.status)
            }
            return true
        }
        filtered.sort(by: Self.compareAlertStates)
        if let limit {
            filtered = Array(filtered.prefix(limit))
        }
        return filtered
    }

    private static func statusSortRank(_ status: AlertStatus) -> Int {
        switch status {
        case .firing:
            return 0
        case .pending:
            return 1
        case .ok:
            return 2
        }
    }

    private static func canonicalStates(_ raw: [AlertStatus]) -> [AlertStatus] {
        Array(Set(raw)).sorted { lhs, rhs in
            statusSortRank(lhs) < statusSortRank(rhs)
        }
    }
}

/// Local sort and post-sort limit projection applied by `issue_list` widgets to `listIssues` results.
///
/// Observe's `GET /v1/issues` endpoint always orders by `last_seen_ns DESC` before applying its `limit`.
/// For `.events` and `.firstSeen` ordering, the planner avoids premature server-side truncation and
/// applies deterministic local sorting before capping to ``limit``.
public struct DashboardIssueProjection: Sendable, Hashable {
    /// Server default page size when `GET /v1/issues` omits `limit`.
    public static let defaultServerIssueLimit = 100
    /// Bounded high candidate fetch limit used when locally sorting by `.events` or `.firstSeen`
    /// on Observe's `last_seen`-ordered `GET /v1/issues` endpoint.
    public static let alternateOrderCandidateLimit = 1_000

    /// Effective sort order (`last_seen` by default, matching the server).
    public let orderBy: DashboardIssueOrderBy
    /// Optional maximum number of ranked issues to keep (`nil` = unlimited).
    public let limit: Int?

    public init(
        orderBy: DashboardIssueOrderBy = .lastSeen,
        limit: Int? = nil
    ) {
        self.orderBy = orderBy
        self.limit = limit.flatMap { $0 > 0 ? $0 : nil }
    }

    /// Sorts `issues` deterministically according to ``orderBy`` with `groupID` tie-break and applies ``limit``.
    public func project(_ issues: [IssueGroup]) -> [IssueGroup] {
        let sorted = issues.sorted { lhs, rhs in
            switch orderBy {
            case .events:
                if lhs.eventCount != rhs.eventCount {
                    return lhs.eventCount > rhs.eventCount
                }
                return lhs.groupID < rhs.groupID
            case .lastSeen:
                if lhs.lastSeen != rhs.lastSeen {
                    return lhs.lastSeen > rhs.lastSeen
                }
                return lhs.groupID < rhs.groupID
            case .firstSeen:
                if lhs.firstSeen != rhs.firstSeen {
                    return lhs.firstSeen < rhs.firstSeen
                }
                return lhs.groupID < rhs.groupID
            }
        }
        if let limit {
            return Array(sorted.prefix(limit))
        }
        return sorted
    }
}
