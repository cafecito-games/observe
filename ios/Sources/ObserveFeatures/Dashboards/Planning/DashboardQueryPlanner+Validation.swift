// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateCommonWidgetOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widget.heatmapMode != nil && widgetType != .heatmap {
            throw .invalidWidgetConfiguration(reason: "heatmap_mode only applies to heatmap widgets")
        }
        try validateOptionalDurationField(widget.range, field: "range")
        try validateOptionalDurationField(widget.step, field: "step")
        if !widget.aggregations.isEmpty && widgetType != .quantileBand {
            throw .invalidAggregation(reason: "aggs is only supported on quantile_band widgets")
        }
        try validateNumericWidgetOptions(widget)
        if widget.style != nil && widgetType != .meter {
            throw .invalidWidgetConfiguration(reason: "style is only supported on meter widgets")
        }
        try validateAggregationOrderOption(widget, widgetType: widgetType)
        try validateStackModeOption(widget, widgetType: widgetType)
        try validatePieOptions(widget, widgetType: widgetType)
        if let colourBy = widget.colourBy {
            try validateColourThresholds(colourBy)
        }
        if let threshold = widget.threshold, !threshold.value.isFinite {
            throw .invalidNumericField(field: "threshold.value", reason: "threshold value must be a finite number")
        }
        _ = try validateGroupBy(widget.groupBy)
    }

    private static func validateNumericWidgetOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        if let top = widget.top, top < 0 {
            throw .invalidNumericField(field: "top", reason: "top must be non-negative")
        }
        if let limit = widget.limit, limit < 0 {
            throw .invalidNumericField(field: "limit", reason: "limit must be non-negative")
        }
        if let ofValue = widget.of, !ofValue.isFinite || ofValue <= 0 {
            throw .invalidNumericField(field: "of", reason: "of must be a finite positive number")
        }
        if let minMs = widget.minimumDurationMilliseconds, !minMs.isFinite || minMs < 0 {
            throw .invalidNumericField(field: "min_ms", reason: "min_ms must be a finite non-negative number")
        }
    }

    private static func validateAggregationOrderOption(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard widget.aggregationOrder != nil else {
            return
        }
        let hasFormula = DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil
        if widgetType != .stat && widgetType != .meter {
            throw .invalidWidgetConfiguration(reason: "agg_order only applies to stat and meter widgets")
        }
        if !hasFormula {
            throw .invalidWidgetConfiguration(reason: "agg_order only applies to a widget with a formula")
        }
    }

    private static func validateStackModeOption(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard let stackMode = widget.stackMode else {
            return
        }
        if widgetType != .stackedArea {
            throw .invalidWidgetConfiguration(reason: "stack_mode is only supported on stacked_area widgets")
        }
        if stackMode == .percent, let threshold = widget.threshold, threshold.value.isFinite {
            if threshold.value < 0 || threshold.value > 100 {
                throw .invalidNumericField(
                    field: "threshold.value",
                    reason: "threshold value must be between 0 and 100 when stack_mode is percent"
                )
            }
        }
    }

    private static func validatePieOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if widgetType == .pie, let aggregation = widget.aggregation {
            let additiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]
            if !additiveAggregations.contains(aggregation) {
                throw .invalidAggregation(
                    reason: "pie does not allow non-additive aggregation '\(aggregation.rawValue)'"
                )
            }
        }
        if widget.pieStyle != nil && widgetType != .pie {
            throw .invalidWidgetConfiguration(reason: "pie_style is only supported on pie widgets")
        }
        if widget.showTotal {
            if widgetType != .pie {
                throw .invalidWidgetConfiguration(reason: "show_total is only supported on pie widgets")
            }
            if widget.effectivePieStyle != .donut {
                throw .invalidWidgetConfiguration(reason: "show_total requires pie_style: donut")
            }
        }
        if widget.pieLabels != nil && widgetType != .pie {
            throw .invalidWidgetConfiguration(reason: "pie_labels is only supported on pie widgets")
        }
    }

    private static func validateColourThresholds(
        _ colour: DashboardColourThresholds
    ) throws(DashboardPlanningError) {
        let entries: [(String, Double?)] = [
            ("colour_by.warn_above", colour.warnAbove),
            ("colour_by.critical_above", colour.criticalAbove),
            ("colour_by.warn_below", colour.warnBelow),
            ("colour_by.critical_below", colour.criticalBelow),
        ]
        guard entries.contains(where: { $0.1 != nil }) else {
            throw .invalidWidgetConfiguration(reason: "colour_by must set at least one threshold")
        }
        for (field, value) in entries {
            if let value, !value.isFinite {
                throw .invalidNumericField(field: field, reason: "must be a finite number")
            }
        }
        if let warnAbove = colour.warnAbove, let criticalAbove = colour.criticalAbove, criticalAbove < warnAbove {
            throw .invalidWidgetConfiguration(
                reason: "critical_above must be greater than or equal to warn_above"
            )
        }
        if let warnBelow = colour.warnBelow, let criticalBelow = colour.criticalBelow, criticalBelow > warnBelow {
            throw .invalidWidgetConfiguration(
                reason: "critical_below must be less than or equal to warn_below"
            )
        }
    }

    internal static func validateMeterDenominator(_ denominator: Double?) throws(DashboardPlanningError) {
        guard let denominator else {
            throw .invalidNumericField(field: "of", reason: "meter widget requires a positive denominator in of")
        }
        guard denominator.isFinite, denominator > 0 else {
            throw .invalidNumericField(field: "of", reason: "of must be a finite positive number")
        }
    }

    internal static func validateOptionalDurationField(
        _ raw: String?,
        field: String
    ) throws(DashboardPlanningError) {
        guard let raw, !raw.isEmpty else {
            return
        }
        guard DashboardDurationParser.parsePositiveDuration(raw) != nil else {
            throw .invalidDuration(field: field, rawValue: raw)
        }
    }

    internal static func validateSourceMutualExclusivity(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let hasQuery = DashboardVariableResolver.normalizeOptionalRawString(widget.query) != nil
        let hasFormula = DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil
        let hasInlineMetric =
            DashboardVariableResolver.normalizeOptionalRawString(widget.metric)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .isEmpty == false
        let hasInline = hasInlineMetric || widget.source != nil

        let count = (hasQuery ? 1 : 0) + (hasFormula ? 1 : 0) + (hasInline ? 1 : 0)
        if count > 1 {
            throw .invalidDataSource(reason: "widget cannot combine query, formula, and inline metric/source")
        }
    }

    internal static func rejectTelemetryQuerySources(
        _ widget: DashboardWidget,
        widgetTypeName: String
    ) throws(DashboardPlanningError) {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.query) != nil {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept query")
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept formula")
        }
        let metric = DashboardVariableResolver.normalizeOptionalRawString(widget.metric)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if let metric, !metric.isEmpty {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept metric")
        }
        if widget.source != nil {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept source")
        }
    }

    internal static func validateNamedMetricQuery(
        _ query: DashboardNamedQuery
    ) throws(DashboardPlanningError) {
        if !query.levels.isEmpty {
            throw .invalidDataSource(reason: "levels is only valid for log queries")
        }
        if let search = query.search, !search.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw .invalidDataSource(reason: "q is only valid for log queries")
        }
        if let top = query.top, top < 0 {
            throw .invalidNumericField(field: "top", reason: "top must be non-negative")
        }
    }

    internal static func validateNamedLogQuery(
        _ query: DashboardNamedQuery
    ) throws(DashboardPlanningError) {
        if let metric = query.metric, !metric.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw .invalidDataSource(reason: "metric cannot be set when source is logs")
        }
        if query.aggregation != nil {
            throw .invalidDataSource(reason: "agg cannot be set when source is logs")
        }
        if !query.groupBy.isEmpty {
            throw .invalidDataSource(reason: "group_by cannot be set when source is logs")
        }
        if let top = query.top, top != 0 {
            throw .invalidDataSource(reason: "top cannot be set when source is logs")
        }
    }

    internal static func validateGroupBy(_ groupBy: [String]) throws(DashboardPlanningError) -> [String] {
        var seen: Set<String> = []
        for dimension in groupBy {
            guard !dimension.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                throw .invalidGroupBy(reason: "group_by dimension must not be empty")
            }
            guard seen.insert(dimension).inserted else {
                throw .invalidGroupBy(reason: "duplicate group_by dimension '\(dimension)'")
            }
        }
        return groupBy.sorted()
    }

    internal static func resolveTop(
        widgetTop: Int?,
        namedQueryTop: Int?
    ) throws(DashboardPlanningError) -> Int? {
        if let widgetTop, widgetTop < 0 {
            throw .invalidNumericField(field: "top", reason: "top must be non-negative")
        }
        if let namedQueryTop, namedQueryTop < 0 {
            throw .invalidNumericField(field: "top", reason: "top must be non-negative")
        }
        let effective = widgetTop ?? namedQueryTop
        if let effective, effective > 0 {
            return effective
        }
        return nil
    }

    internal static func validateOptionalLimit(_ limit: Int?) throws(DashboardPlanningError) -> Int? {
        guard let limit else {
            return nil
        }
        guard limit >= 0 else {
            throw .invalidNumericField(field: "limit", reason: "limit must be non-negative")
        }
        return limit > 0 ? limit : nil
    }
}
