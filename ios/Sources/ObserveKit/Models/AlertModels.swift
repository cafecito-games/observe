// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Evaluation state-machine status of an Observe alert rule.
public enum AlertStatus: String, Sendable, Hashable, CaseIterable, Codable {
    case ok
    case pending
    case firing
}

/// Severity classification of an Observe alert rule, ordered `.info < .warning < .critical`.
public enum AlertSeverity: String, Sendable, Hashable, CaseIterable, Comparable, Codable {
    case info
    case warning
    case critical

    private var sortOrder: Int {
        switch self {
        case .info:
            return 0
        case .warning:
            return 1
        case .critical:
            return 2
        }
    }

    public static func < (lhs: AlertSeverity, rhs: AlertSeverity) -> Bool {
        lhs.sortOrder < rhs.sortOrder
    }

    /// Parses a wire severity string, applying Observe's default `.warning` when absent or empty.
    internal static func fromWire(_ rawValue: String?, typeName: String = "AlertState") throws -> AlertSeverity {
        guard let rawValue else {
            return .warning
        }
        let normalized = rawValue.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalized.isEmpty {
            return .warning
        }
        switch normalized {
        case "info":
            return .info
        case "warning", "warn":
            return .warning
        case "critical":
            return .critical
        default:
            throw MappingError(
                typeName: typeName,
                field: "severity",
                reason: "unrecognized alert severity '\(rawValue)'"
            )
        }
    }
}

/// Identifying metadata for an evaluated alert rule (or grouped rule instance).
public struct AlertRuleMetadata: Sendable, Hashable, Identifiable {
    public var id: String {
        if let groupKey {
            return "\(ruleID):\(groupKey)"
        }
        return ruleID
    }

    public let ruleID: String
    public let groupKey: String?
    public let severity: AlertSeverity

    public init(ruleID: String, groupKey: String? = nil, severity: AlertSeverity) {
        self.ruleID = ruleID
        self.groupKey = groupKey
        self.severity = severity
    }
}

/// Live evaluation state of an alert rule (or rule + group) returned by `GET /v1/alerts`.
public struct AlertState: Sendable, Hashable, Identifiable {
    public var id: String {
        ruleMetadata.id
    }

    public let ruleID: String
    public let groupKey: String?
    public let status: AlertStatus
    public let severity: AlertSeverity
    public let since: Date
    public let lastEvaluatedAt: Date
    public let lastNotifiedAt: Date?
    public let lastValue: Double?
    public let lastMessage: String?

    /// Rule identity and severity metadata derived from this alert state.
    public var ruleMetadata: AlertRuleMetadata {
        AlertRuleMetadata(ruleID: ruleID, groupKey: groupKey, severity: severity)
    }

    public init(
        ruleID: String,
        groupKey: String? = nil,
        status: AlertStatus,
        severity: AlertSeverity,
        since: Date,
        lastEvaluatedAt: Date,
        lastNotifiedAt: Date? = nil,
        lastValue: Double? = nil,
        lastMessage: String? = nil
    ) {
        self.ruleID = ruleID
        self.groupKey = groupKey
        self.status = status
        self.severity = severity
        self.since = since
        self.lastEvaluatedAt = lastEvaluatedAt
        self.lastNotifiedAt = lastNotifiedAt
        self.lastValue = lastValue
        self.lastMessage = lastMessage
    }
}

/// Historical alert state transition returned inside ``AlertsSnapshot``.
public struct AlertTransition: Sendable, Hashable, Identifiable {
    public let id: Int64
    public let ruleID: String
    public let groupKey: String?
    public let transitionedAt: Date
    public let fromStatus: AlertStatus
    public let toStatus: AlertStatus
    public let value: Double?
    public let summary: String
    public let notified: Bool
    public let notifyError: String?

    public init(
        id: Int64,
        ruleID: String,
        groupKey: String? = nil,
        transitionedAt: Date,
        fromStatus: AlertStatus,
        toStatus: AlertStatus,
        value: Double? = nil,
        summary: String,
        notified: Bool,
        notifyError: String? = nil
    ) {
        self.id = id
        self.ruleID = ruleID
        self.groupKey = groupKey
        self.transitionedAt = transitionedAt
        self.fromStatus = fromStatus
        self.toStatus = toStatus
        self.value = value
        self.summary = summary
        self.notified = notified
        self.notifyError = notifyError
    }
}

/// Combined live alert states and recent state transition history returned by `GET /v1/alerts`.
public struct AlertsSnapshot: Sendable, Hashable {
    public let states: [AlertState]
    public let history: [AlertTransition]

    public var firingCount: Int {
        states.filter { $0.status == .firing }.count
    }

    public var pendingCount: Int {
        states.filter { $0.status == .pending }.count
    }

    public var healthyCount: Int {
        states.filter { $0.status == .ok }.count
    }

    public init(states: [AlertState], history: [AlertTransition]) {
        self.states = states
        self.history = history
    }
}
