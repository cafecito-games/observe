// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Sort direction for `table` widgets (`.desc` by default, or `.asc`).
public enum DashboardTableSortDirection: String, Sendable, Hashable, CaseIterable, Codable {
    case asc
    case desc
}

/// Ordered metric or formula column inside a `table` widget.
public struct DashboardTableColumn: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String?
    public let query: String?
    public let formula: String?
    public let aggregation: MetricAggregation?
    public let aggregationOrder: DashboardAggregationOrder?
    public let unit: String?
    public let sparkline: Bool
    public let colourBy: DashboardColourThresholds?
    public let unknownFields: [String: JSONValue]

    /// Effective aggregation order for formula columns, defaulting to `.before`.
    public var effectiveAggregationOrder: DashboardAggregationOrder {
        aggregationOrder ?? .before
    }

    /// Trimmed display label when non-empty, otherwise the column identifier.
    public var effectiveLabel: String {
        if let trimmed = label?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
            return trimmed
        }
        return id
    }

    public init(
        id: String,
        label: String? = nil,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        unit: String? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholds? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.id = id
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.aggregationOrder = aggregationOrder
        self.unit = unit
        self.sparkline = sparkline
        self.colourBy = colourBy
        self.unknownFields = unknownFields
    }
}

/// Default sort column and direction for a `table` widget.
public struct DashboardTableSort: Sendable, Hashable {
    /// Default sort direction when `direction` is omitted.
    public static let defaultDirection: DashboardTableSortDirection = .desc

    public let column: String
    public let direction: DashboardTableSortDirection?
    public let unknownFields: [String: JSONValue]

    /// Effective sort direction, defaulting to `.desc` when omitted.
    public var effectiveDirection: DashboardTableSortDirection {
        direction ?? Self.defaultDirection
    }

    public init(
        column: String,
        direction: DashboardTableSortDirection? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.column = column
        self.direction = direction
        self.unknownFields = unknownFields
    }
}
