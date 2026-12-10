// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// A configured destination that can receive alert notifications.
public struct AlertDestination: Sendable, Hashable, Identifiable {
    public var id: String { name }

    public let name: String
    public let type: String
    public let mode: String?
    public let isDefault: Bool

    public init(name: String, type: String, mode: String? = nil, isDefault: Bool = false) {
        self.name = name
        self.type = type
        self.mode = mode
        self.isDefault = isDefault
    }
}

/// Editable values needed to create or update one metric threshold alert.
public struct MetricAlertRuleRequest: Sendable, Hashable {
    public let ruleSetName: String
    public let ruleID: String
    public let project: String
    public let metric: String
    public let aggregation: String
    public let windowSeconds: Int64
    public let filters: [String: String]
    public let groupBy: [String]
    public let comparisonOperator: String
    public let threshold: Double
    public let forSeconds: Int64
    public let repeatIntervalSeconds: Int64
    public let notificationDestination: String
    public let notifyResolved: Bool
    public let severity: AlertSeverity

    public init(
        ruleSetName: String,
        ruleID: String,
        project: String,
        metric: String,
        aggregation: String,
        windowSeconds: Int64,
        filters: [String: String] = [:],
        groupBy: [String] = [],
        comparisonOperator: String,
        threshold: Double,
        forSeconds: Int64,
        repeatIntervalSeconds: Int64 = 1_800,
        notificationDestination: String,
        notifyResolved: Bool = true,
        severity: AlertSeverity
    ) {
        self.ruleSetName = ruleSetName
        self.ruleID = ruleID
        self.project = project
        self.metric = metric
        self.aggregation = aggregation
        self.windowSeconds = windowSeconds
        self.filters = filters
        self.groupBy = groupBy
        self.comparisonOperator = comparisonOperator
        self.threshold = threshold
        self.forSeconds = forSeconds
        self.repeatIntervalSeconds = repeatIntervalSeconds
        self.notificationDestination = notificationDestination
        self.notifyResolved = notifyResolved
        self.severity = severity
    }
}

/// Server acknowledgement after an alert rule is created or updated.
public struct AlertRuleCreationResult: Sendable, Hashable {
    public let ruleSetName: String
    public let revision: Int64
    public let createdRuleIDs: [String]
    public let updatedRuleIDs: [String]

    public init(
        ruleSetName: String,
        revision: Int64,
        createdRuleIDs: [String],
        updatedRuleIDs: [String]
    ) {
        self.ruleSetName = ruleSetName
        self.revision = revision
        self.createdRuleIDs = createdRuleIDs
        self.updatedRuleIDs = updatedRuleIDs
    }
}
