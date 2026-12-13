// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects whether a scalar formula widget aggregates each operand before evaluating the formula
/// (`.before`, default) or evaluates the formula per bucket before aggregating (`.after`).
public enum DashboardAggregationOrder: String, Sendable, Hashable, CaseIterable, Codable {
    case before
    case after
}

/// Visual presentation style for `meter` widgets (`.linear` by default, or `.radial`).
public enum DashboardMeterStyle: String, Sendable, Hashable, CaseIterable, Codable {
    case linear
    case radial
}

/// Selects whether a `stacked_area` widget stacks raw additive values (`.absolute`, default)
/// or normalizes each positive-total bucket to 100% shares (`.percent`).
public enum DashboardStackMode: String, Sendable, Hashable, CaseIterable, Codable {
    case absolute
    case percent
}

/// Supported visualization modes for `heatmap` dashboard widgets.
public enum DashboardHeatmapMode: String, Sendable, Hashable, CaseIterable, Codable {
    case group
    case distribution
}

/// Supported comparison periods for stat widgets.
public enum DashboardCompareMode: String, Sendable, Hashable, CaseIterable, Codable {
    case previousWindow = "previous_window"
}

/// Selects whether a `pie` widget renders as a solid pie (`.pie`, default) or a hollow donut ring (`.donut`).
public enum DashboardPieStyle: String, Sendable, Hashable, CaseIterable, Codable {
    case pie
    case donut
}

/// Selects how slice labels are displayed on a `pie` widget.
public enum DashboardPieLabels: String, Sendable, Hashable, CaseIterable, Codable {
    case percent
    case value
    case both
    case none
}

/// Supported issue sort orders for `issue_list` widgets.
public enum DashboardIssueOrderBy: String, Sendable, Hashable, CaseIterable, Codable {
    case events
    case lastSeen = "last_seen"
    case firstSeen = "first_seen"
}

/// Comparison operator for horizontal reference lines on time-series charts.
public enum DashboardThresholdOperator: String, Sendable, Hashable, CaseIterable, Codable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="
}

/// Severity-based colouring thresholds for stat, meter, and bar widgets.
public struct DashboardColourThresholds: Sendable, Hashable {
    public let warnAbove: Double?
    public let criticalAbove: Double?
    public let warnBelow: Double?
    public let criticalBelow: Double?
    public let unknownFields: [String: JSONValue]

    public init(
        warnAbove: Double? = nil,
        criticalAbove: Double? = nil,
        warnBelow: Double? = nil,
        criticalBelow: Double? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.warnAbove = warnAbove
        self.criticalAbove = criticalAbove
        self.warnBelow = warnBelow
        self.criticalBelow = criticalBelow
        self.unknownFields = unknownFields
    }
}

/// Horizontal reference threshold line rendered on time-series chart widgets.
public struct DashboardThresholdRule: Sendable, Hashable {
    public let op: DashboardThresholdOperator
    public let value: Double
    public let label: String?
    public let unknownFields: [String: JSONValue]

    public init(
        op: DashboardThresholdOperator,
        value: Double,
        label: String? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.op = op
        self.value = value
        self.label = label
        self.unknownFields = unknownFields
    }
}
