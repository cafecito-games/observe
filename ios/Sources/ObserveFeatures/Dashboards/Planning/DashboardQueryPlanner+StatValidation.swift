// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal enum StatComparisonWindowPlan: Sendable, Equatable {
        case none
        case previousWindow
        case shifted(offsetSeconds: TimeInterval)
    }

    internal static func validateStatTargetAndComparisonOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        try validateStatCompareModeAndOffset(widget, widgetType: widgetType)
        try validateStatCompareModifiers(widget, widgetType: widgetType)
        try validateStatTarget(widget, widgetType: widgetType)
    }

    private static func validateStatCompareModeAndOffset(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widget.compare != nil && widgetType != .stat {
            throw .invalidWidgetConfiguration(reason: "compare is only supported on stat widgets")
        }
        guard let rawOffset = widget.compareOffset else {
            return
        }
        if widgetType != .stat {
            throw .invalidWidgetConfiguration(reason: "compare_offset is only supported on stat widgets")
        }
        guard !rawOffset.isEmpty, DashboardDurationParser.parsePositiveDuration(rawOffset) != nil else {
            throw .invalidDuration(field: "compare_offset", rawValue: rawOffset)
        }
        if widget.compare != nil {
            let reason =
                "cannot combine compare and compare_offset; choose either compare: previous_window "
                + "or compare_offset"
            throw .invalidWidgetConfiguration(reason: reason)
        }
    }

    private static func validateStatCompareModifiers(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        let hasActiveComparison = widget.compare != nil || (widget.compareOffset?.isEmpty == false)
        if widget.compareDisplay != nil {
            if widgetType != .stat {
                throw .invalidWidgetConfiguration(reason: "compare_display is only supported on stat widgets")
            }
            if !hasActiveComparison {
                throw .invalidWidgetConfiguration(reason: "compare_display requires compare or compare_offset")
            }
        }
        if widget.trendPolarity != nil {
            if widgetType != .stat {
                throw .invalidWidgetConfiguration(reason: "trend_polarity is only supported on stat widgets")
            }
            if !hasActiveComparison {
                throw .invalidWidgetConfiguration(reason: "trend_polarity requires compare or compare_offset")
            }
        }
    }

    private static func validateStatTarget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard let target = widget.target else {
            return
        }
        if widgetType != .stat {
            throw .invalidWidgetConfiguration(reason: "target is only supported on stat widgets")
        }
        if !target.isFinite || target <= 0 {
            throw .invalidNumericField(field: "target", reason: "target must be a finite positive number")
        }
    }

    internal static func resolveStatComparisonWindowPlan(
        for widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> StatComparisonWindowPlan {
        guard widgetType == .stat else {
            return .none
        }
        if widget.compare == .previousWindow {
            return .previousWindow
        }
        guard let rawOffset = widget.compareOffset, !rawOffset.isEmpty else {
            return .none
        }
        guard let offsetSeconds = DashboardDurationParser.parsePositiveDuration(rawOffset) else {
            throw .invalidDuration(field: "compare_offset", rawValue: rawOffset)
        }
        let shifted = window.shifted(by: -offsetSeconds)
        guard shifted.from.timeIntervalSince1970.isFinite,
            shifted.to.timeIntervalSince1970.isFinite,
            shifted.from.timeIntervalSince1970 >= 0,
            shifted.to.timeIntervalSince1970 >= 0,
            shifted.from < shifted.to,
            shifted.duration.isFinite,
            shifted.duration > 0
        else {
            throw .invalidTimeRange(
                reason: "compare_offset '\(rawOffset)' shifts comparison window before representable timestamp bounds"
            )
        }
        return .shifted(offsetSeconds: offsetSeconds)
    }

    internal static func resolveFormulaComparisonPlan(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> (compareMode: DashboardCompareMode?, offsetSeconds: TimeInterval?) {
        switch try resolveStatComparisonWindowPlan(for: widget, widgetType: widgetType, window: window) {
        case .none:
            return (nil, nil)
        case .previousWindow:
            return (.previousWindow, nil)
        case .shifted(let offsetSeconds):
            return (nil, offsetSeconds)
        }
    }

    internal static func resolveLogComparisonRequest(
        primary: CanonicalLogRequest,
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> DashboardRequestKey? {
        switch try resolveStatComparisonWindowPlan(for: widget, widgetType: widgetType, window: window) {
        case .none:
            return nil
        case .previousWindow:
            return .log(primary.previousWindowRequest)
        case .shifted(let offsetSeconds):
            return .log(primary.shiftedRequest(by: -offsetSeconds))
        }
    }

    internal static func makeShiftedFormulaComparisonRequest(
        input: SingleWidgetBatchInput,
        primaryName: String
    ) -> (request: DashboardRequestKey, formulaName: String)? {
        guard let offsetSeconds = input.comparisonOffsetSeconds else {
            return nil
        }
        let baselineFormulas: [CanonicalBatchMetricFormula] =
            input.graph.helperFormulas.map { helper in
                CanonicalBatchMetricFormula(name: helper.name, expression: helper.expression, output: .scalar)
            } + [makeFormulaItem(name: primaryName, spec: input.primarySpec)]
        let baselineBatch = CanonicalMetricBatchRequest(
            window: input.leaves.window.shifted(by: -offsetSeconds),
            step: input.leaves.step,
            queries: input.leaves.queries,
            formulas: baselineFormulas
        )
        return (.metricBatch(baselineBatch), primaryName)
    }
}
