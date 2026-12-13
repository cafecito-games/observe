// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateGeoMapOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widget.mapScope != nil && widgetType != .geoMap {
            throw .invalidWidgetConfiguration(reason: "map_scope is only supported on geo_map widgets")
        }
        if let regionDimension = widget.regionDimension {
            if widgetType != .geoMap {
                throw .invalidWidgetConfiguration(reason: "region_dimension is only supported on geo_map widgets")
            }
            if regionDimension.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                throw .invalidWidgetConfiguration(reason: "region_dimension must not be blank")
            }
        }
        guard widgetType == .geoMap else {
            return
        }
        try validateGeoMapConflictingOptions(widget)
    }

    internal static func validateGeoMapFormulaLeaves(
        widget: DashboardWidget,
        leaves: ResolvedFormulaLeaves
    ) throws(DashboardPlanningError) {
        guard !leaves.queries.isEmpty else {
            throw .invalidFormula(
                reason: "geo_map requires exactly one group_by dimension on referenced queries; got 0")
        }
        for leaf in leaves.queries where leaf.groupBy.count != 1 {
            throw .invalidFormula(
                reason:
                    "geo_map formula leaf query '\(leaf.name)' requires exactly one group_by dimension; "
                    + "got \(leaf.groupBy.count)"
            )
        }
        try validateGeoMapGrouping(widget: widget, effectiveGroupBy: leaves.groupedDimensions, isFormula: true)
    }

    internal static func validateGeoMapGrouping(
        widget: DashboardWidget,
        effectiveGroupBy: [String],
        isFormula: Bool
    ) throws(DashboardPlanningError) {
        guard effectiveGroupBy.count == 1 else {
            let reason =
                isFormula
                ? "geo_map requires exactly one group_by dimension on referenced queries; got \(effectiveGroupBy.count)"
                : "geo_map requires exactly one group_by dimension; got \(effectiveGroupBy.count)"
            if isFormula {
                throw .invalidFormula(reason: reason)
            }
            throw .invalidGroupBy(reason: reason)
        }
        if let regionDimension = widget.regionDimension {
            let trimmed = regionDimension.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && regionDimension != effectiveGroupBy[0] {
                let expected = effectiveGroupBy[0]
                throw .invalidWidgetConfiguration(
                    reason: "region_dimension '\(regionDimension)' does not match group_by dimension '\(expected)'"
                )
            }
        }
    }

    private static func validateGeoMapConflictingOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let conflicts: [(Bool, String)] = [
            (widget.compare != nil, "compare is not supported on geo_map widgets"),
            (widget.sparkline, "sparkline is not supported on geo_map widgets"),
            (widget.of != nil, "of is only supported on meter widgets"),
            (widget.threshold != nil, "threshold is not supported on geo_map widgets; use colour_by instead"),
            (!(widget.search?.isEmpty ?? true), "q is not supported on geo_map widgets"),
            (!widget.levels.isEmpty, "levels is not supported on geo_map widgets"),
            (!(widget.markdown?.isEmpty ?? true), "markdown is not supported on geo_map widgets"),
            (widget.ruleset != nil, "ruleset is not supported on geo_map widgets"),
            (!widget.states.isEmpty, "states is not supported on geo_map widgets"),
            (widget.status != nil, "status is not supported on geo_map widgets"),
            (widget.level != nil, "level is not supported on geo_map widgets"),
            (widget.orderBy != nil, "order_by is not supported on geo_map widgets"),
            (widget.service != nil, "service is not supported on geo_map widgets"),
            (widget.operation != nil, "op is not supported on geo_map widgets"),
            (widget.name != nil, "name is not supported on geo_map widgets"),
            (widget.minimumDurationMilliseconds != nil, "min_ms is not supported on geo_map widgets"),
            (widget.release != nil, "release is not supported on geo_map widgets"),
            (widget.environment != nil, "env is not supported on geo_map widgets"),
            (widget.limit != nil, "limit is not supported on geo_map widgets"),
        ]
        for (isConflicting, reason) in conflicts where isConflicting {
            throw .invalidWidgetConfiguration(reason: reason)
        }
    }
}
