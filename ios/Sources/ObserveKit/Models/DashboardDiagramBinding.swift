// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Telemetry binding attaching a declared query or formula reading to a stable target
/// inside a Mermaid `diagram` widget.
public struct DashboardDiagramBinding: Sendable, Hashable {
    /// Maximum total bindings permitted on a single diagram widget.
    public static let maxBindingsPerWidget = 64
    /// Maximum bindings permitted on a single diagram target.
    public static let maxBindingsPerTarget = 4

    public let target: String
    public let label: String?
    public let query: String?
    public let formula: String?
    public let aggregation: MetricAggregation?
    public let aggregationOrder: DashboardAggregationOrder?
    public let unit: String?
    public let warnAbove: Double?
    public let criticalAbove: Double?
    public let warnBelow: Double?
    public let criticalBelow: Double?
    public let unknownFields: [String: JSONValue]

    /// Effective aggregation order for formula bindings, defaulting to `.before`.
    public var effectiveAggregationOrder: DashboardAggregationOrder {
        aggregationOrder ?? .before
    }

    /// Projected severity thresholds when at least one bound is configured, otherwise `nil`.
    public var colourThresholds: DashboardColourThresholds? {
        guard warnAbove != nil || criticalAbove != nil || warnBelow != nil || criticalBelow != nil else {
            return nil
        }
        return DashboardColourThresholds(
            warnAbove: warnAbove,
            criticalAbove: criticalAbove,
            warnBelow: warnBelow,
            criticalBelow: criticalBelow
        )
    }

    public init(
        target: String,
        label: String? = nil,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        unit: String? = nil,
        warnAbove: Double? = nil,
        criticalAbove: Double? = nil,
        warnBelow: Double? = nil,
        criticalBelow: Double? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.target = target
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.aggregationOrder = aggregationOrder
        self.unit = unit
        self.warnAbove = warnAbove
        self.criticalAbove = criticalAbove
        self.warnBelow = warnBelow
        self.criticalBelow = criticalBelow
        self.unknownFields = unknownFields
    }
}
