// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Compiled execution metadata for one ordered column inside a `table` widget.
public struct DashboardTableColumnExecution: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let requestKey: DashboardRequestKey
    public let formulaTarget: DashboardFormulaTarget?
    public let effectiveAggregation: MetricAggregation
    public let explicitStep: TimeInterval?
    public let unit: String?
    public let sparkline: Bool
    public let colourBy: DashboardColourThresholds?

    public init(
        id: String,
        label: String,
        requestKey: DashboardRequestKey,
        formulaTarget: DashboardFormulaTarget? = nil,
        effectiveAggregation: MetricAggregation,
        explicitStep: TimeInterval? = nil,
        unit: String? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholds? = nil
    ) {
        self.id = id
        self.label = label
        self.requestKey = requestKey
        self.formulaTarget = formulaTarget
        self.effectiveAggregation = effectiveAggregation
        self.explicitStep = explicitStep
        self.unit = unit
        self.sparkline = sparkline
        self.colourBy = colourBy
    }

    /// Returns a copy with an updated canonical request key and formula target after batch coalescing.
    public func remapping(
        requestKey: DashboardRequestKey,
        formulaTarget: DashboardFormulaTarget?
    ) -> DashboardTableColumnExecution {
        DashboardTableColumnExecution(
            id: id,
            label: label,
            requestKey: requestKey,
            formulaTarget: formulaTarget,
            effectiveAggregation: effectiveAggregation,
            explicitStep: explicitStep,
            unit: unit,
            sparkline: sparkline,
            colourBy: colourBy
        )
    }
}

/// Compiled execution plan for a `table` widget joining columns by shared group dimensions.
public struct DashboardTableExecutionPlan: Sendable, Hashable {
    /// Canonical row-label display order of shared group dimensions (from the first resolved column).
    public let groupDimensions: [String]
    /// Ordered metric and formula column execution plans.
    public let columns: [DashboardTableColumnExecution]
    /// Initial sort column ID (`widget.sort?.column ?? columns[0].id`).
    public let defaultSortColumnID: String
    /// Initial sort direction (`widget.sort?.effectiveDirection ?? .desc`).
    public let defaultSortDirection: DashboardTableSortDirection
    /// Post-sort rendered row cap (`limit > 0 ? limit : DashboardWidget.defaultTableRowLimit`).
    public let rowLimit: Int

    public init(
        groupDimensions: [String],
        columns: [DashboardTableColumnExecution],
        defaultSortColumnID: String,
        defaultSortDirection: DashboardTableSortDirection,
        rowLimit: Int
    ) {
        self.groupDimensions = groupDimensions
        self.columns = columns
        self.defaultSortColumnID = defaultSortColumnID
        self.defaultSortDirection = defaultSortDirection
        self.rowLimit = rowLimit
    }
}
