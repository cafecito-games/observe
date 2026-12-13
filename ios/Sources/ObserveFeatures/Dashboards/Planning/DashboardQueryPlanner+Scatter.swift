// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private struct ResolvedScatterAxisQuery {
        let name: String
        let namedQuery: DashboardNamedQuery
        let metricName: String
        let groupBy: [String]
        let explicitStep: TimeInterval?
        let window: DashboardAbsoluteWindow
    }

    private struct DisallowedScatterField {
        let isSet: Bool
        let reason: String
    }

    private struct DeclaredScatterQuery {
        let name: String
        let namedQuery: DashboardNamedQuery
        let metricName: String
    }

    internal static func validateScatterWidgetOptions(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard widgetType == .scatter else {
            try rejectScatterOnlyOptions(widget)
            return
        }
        let optionalStrings: [(String, String?)] = [
            ("x_label", widget.xLabel),
            ("y_label", widget.yLabel),
            ("x_unit", widget.xUnit),
            ("y_unit", widget.yUnit),
        ]
        for (field, value) in optionalStrings {
            if let value, value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                throw .invalidWidgetConfiguration(reason: "\(field) must not be empty")
            }
        }
        if let maxPoints = widget.maxPoints, !(1...DashboardWidget.maxScatterPoints).contains(maxPoints) {
            throw .invalidNumericField(
                field: "max_points",
                reason: "max_points must be between 1 and \(DashboardWidget.maxScatterPoints)"
            )
        }
    }

    private static func rejectScatterOnlyOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let disallowed: [(String, Bool)] = [
            ("x_query", widget.xQuery != nil),
            ("y_query", widget.yQuery != nil),
            ("x_label", widget.xLabel != nil),
            ("y_label", widget.yLabel != nil),
            ("x_unit", widget.xUnit != nil),
            ("y_unit", widget.yUnit != nil),
            ("max_points", widget.maxPoints != nil),
        ]
        for (field, isSet) in disallowed where isSet {
            throw .invalidWidgetConfiguration(reason: "\(field) is only supported on scatter widgets")
        }
    }

    internal static func compileScatterWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try rejectScatterIncompatibleFields(widget)

        let xAxis = try resolveScatterAxisQuery(
            field: "x_query",
            rawName: widget.xQuery,
            widget: widget,
            context: context
        )
        let yAxis = try resolveScatterAxisQuery(
            field: "y_query",
            rawName: widget.yQuery,
            widget: widget,
            context: context
        )

        try validateScatterAxisAgreement(xAxis: xAxis, yAxis: yAxis)

        let xRequest = try buildScatterMetricRequest(axis: xAxis, widget: widget, context: context)
        let yRequest = try buildScatterMetricRequest(axis: yAxis, widget: widget, context: context)

        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metric(xRequest),
                pairedSecondaryRequest: .metric(yRequest)
            )
        )
    }

    private static func rejectScatterIncompatibleFields(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.query) != nil {
            throw .invalidDataSource(reason: "scatter widget uses x_query and y_query rather than query")
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "scatter widget does not support formula; use x_query and y_query")
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.metric) != nil {
            throw .invalidDataSource(reason: "scatter widget uses x_query and y_query rather than inline metric")
        }
        if widget.source != nil {
            throw .invalidDataSource(reason: "scatter widget uses x_query and y_query rather than inline source")
        }
        if widget.aggregation != nil {
            throw .invalidAggregation(
                reason: "scatter widget uses each named query's agg rather than a single widget agg"
            )
        }
        if !widget.groupBy.isEmpty {
            throw .invalidGroupBy(
                reason: "group_by is not valid on a scatter widget; group x_query and y_query instead"
            )
        }
        try rejectScatterUnsupportedDisplayFields(widget)
    }

    private static func rejectScatterUnsupportedDisplayFields(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        let disallowed: [DisallowedScatterField] = [
            DisallowedScatterField(
                isSet: (widget.top ?? 0) != 0,
                reason: "scatter widget does not support top; use max_points to cap plotted points"
            ),
            DisallowedScatterField(
                isSet: DashboardVariableResolver.normalizeOptionalRawString(widget.unit) != nil,
                reason: "scatter widget uses x_unit and y_unit rather than a single unit"
            ),
            DisallowedScatterField(isSet: widget.compare != nil, reason: "scatter widget does not support compare"),
            DisallowedScatterField(isSet: widget.sparkline, reason: "scatter widget does not support sparkline"),
            DisallowedScatterField(
                isSet: widget.colourBy != nil,
                reason: "scatter widget does not support colour_by"
            ),
            DisallowedScatterField(
                isSet: widget.threshold != nil,
                reason: "scatter widget does not support threshold"
            ),
            DisallowedScatterField(isSet: widget.of != nil, reason: "scatter widget does not support of"),
            DisallowedScatterField(
                isSet: DashboardVariableResolver.normalizeOptionalRawString(widget.search) != nil,
                reason: "scatter widget does not support log search"
            ),
            DisallowedScatterField(isSet: !widget.levels.isEmpty, reason: "scatter widget does not support log levels"),
            DisallowedScatterField(
                isSet: (widget.limit ?? 0) != 0,
                reason: "scatter widget does not support limit; use max_points"
            ),
        ]
        for check in disallowed where check.isSet {
            throw .invalidWidgetConfiguration(reason: check.reason)
        }
    }

    private static func resolveScatterAxisQuery(
        field: String,
        rawName: String?,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedScatterAxisQuery {
        let declared = try resolveDeclaredScatterMetricQuery(
            field: field,
            rawName: rawName,
            context: context
        )
        let resolvedGroupBy = try validateGroupBy(declared.namedQuery.groupBy)
        let parsedStep = try resolveScatterExplicitStep(namedQuery: declared.namedQuery, widget: widget)
        let window = try resolveScatterEffectiveWindow(
            namedQuery: declared.namedQuery,
            widget: widget,
            context: context
        )
        return ResolvedScatterAxisQuery(
            name: declared.name,
            namedQuery: declared.namedQuery,
            metricName: declared.metricName,
            groupBy: resolvedGroupBy,
            explicitStep: parsedStep,
            window: window
        )
    }

    private static func resolveDeclaredScatterMetricQuery(
        field: String,
        rawName: String?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DeclaredScatterQuery {
        guard let queryName = DashboardVariableResolver.normalizeOptionalRawString(rawName),
            !queryName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        else {
            throw .invalidDataSource(reason: "scatter widget requires \(field)")
        }
        if context.document.formulas[queryName] != nil {
            throw .namedQueryIsFormula(name: queryName)
        }
        guard let namedQuery = context.document.queries[queryName] else {
            throw .missingNamedQuery(name: queryName)
        }
        if namedQuery.source == .logs {
            throw .invalidDataSource(
                reason: "scatter widget requires a metric query, but '\(queryName)' has source logs"
            )
        }
        try validateNamedMetricQuery(namedQuery)

        guard let metricName = DashboardVariableResolver.normalizeOptionalRawString(namedQuery.metric),
            !metricName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        else {
            throw .invalidDataSource(
                reason: "scatter widget requires a metric query, but '\(queryName)' omits metric"
            )
        }
        if let top = namedQuery.top, top != 0 {
            throw .invalidWidgetConfiguration(
                reason:
                    "query '\(queryName)' sets top, which would truncate series independently before pairing; "
                    + "remove top from the query and use max_points on the scatter widget instead"
            )
        }
        return DeclaredScatterQuery(name: queryName, namedQuery: namedQuery, metricName: metricName)
    }

    private static func resolveScatterExplicitStep(
        namedQuery: DashboardNamedQuery,
        widget: DashboardWidget
    ) throws(DashboardPlanningError) -> TimeInterval? {
        if let rawWidgetStep = DashboardVariableResolver.normalizeOptionalRawString(widget.step) {
            guard DashboardDurationParser.parsePositiveDuration(rawWidgetStep) != nil else {
                throw .invalidDuration(field: "step", rawValue: rawWidgetStep)
            }
        }
        guard
            let rawStep =
                DashboardVariableResolver.normalizeOptionalRawString(namedQuery.step)
                ?? DashboardVariableResolver.normalizeOptionalRawString(widget.step)
        else {
            return nil
        }
        guard let duration = DashboardDurationParser.parsePositiveDuration(rawStep) else {
            throw .invalidDuration(field: "step", rawValue: rawStep)
        }
        return duration
    }

    private static func resolveScatterEffectiveWindow(
        namedQuery: DashboardNamedQuery,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardAbsoluteWindow {
        if let rawWidgetRange = DashboardVariableResolver.normalizeOptionalRawString(widget.range) {
            guard DashboardDurationParser.parsePositiveDuration(rawWidgetRange) != nil else {
                throw .invalidDuration(field: "range", rawValue: rawWidgetRange)
            }
        }
        let rawOverride =
            DashboardVariableResolver.normalizeOptionalRawString(namedQuery.range)
            ?? DashboardVariableResolver.normalizeOptionalRawString(widget.range)
        if let rawOverride {
            guard let seconds = DashboardDurationParser.parsePositiveDuration(rawOverride) else {
                throw .invalidDuration(field: "range", rawValue: rawOverride)
            }
            return DashboardAbsoluteWindow(
                from: context.compiledAt.addingTimeInterval(-seconds),
                to: context.compiledAt
            )
        }
        switch context.boardWindowResult {
        case .success(let window):
            return window
        case .failure(let error):
            throw error
        }
    }

    private static func validateScatterAxisAgreement(
        xAxis: ResolvedScatterAxisQuery,
        yAxis: ResolvedScatterAxisQuery
    ) throws(DashboardPlanningError) {
        let stepDiffers: Bool
        switch (xAxis.explicitStep, yAxis.explicitStep) {
        case (nil, nil):
            stepDiffers = false
        case (.some(let xStep), .some(let yStep)):
            stepDiffers = abs(xStep - yStep) > 1e-6
        default:
            stepDiffers = true
        }
        if stepDiffers {
            let xDesc = xAxis.explicitStep.map { "\($0)s" } ?? "default"
            let yDesc = yAxis.explicitStep.map { "\($0)s" } ?? "default"
            throw .invalidWidgetConfiguration(
                reason:
                    "x_query (\(xAxis.name)=\(xDesc)) and y_query (\(yAxis.name)=\(yDesc)) resolve to different steps"
            )
        }

        let fromDiff = abs(xAxis.window.from.timeIntervalSince(yAxis.window.from))
        let toDiff = abs(xAxis.window.to.timeIntervalSince(yAxis.window.to))
        if fromDiff > 0.001 || toDiff > 0.001 {
            throw .invalidWidgetConfiguration(
                reason: "x_query (\(xAxis.name)) and y_query (\(yAxis.name)) resolve to different windows"
            )
        }

        if Set(xAxis.groupBy) != Set(yAxis.groupBy) {
            let xGroups = xAxis.groupBy.joined(separator: ",")
            let yGroups = yAxis.groupBy.joined(separator: ",")
            throw .invalidGroupBy(
                reason:
                    "x_query (\(xAxis.name)=[\(xGroups)]) and y_query (\(yAxis.name)=[\(yGroups)]) "
                    + "must group by the same dimensions"
            )
        }
    }

    private static func buildScatterMetricRequest(
        axis: ResolvedScatterAxisQuery,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> CanonicalMetricRequest {
        let resolvedProject = try resolveEffectiveProject(
            widget: widget,
            namedQuery: axis.namedQuery,
            context: context
        )
        let effectiveStep = axis.window.timeRange.queryParameters(
            now: context.compiledAt,
            step: axis.explicitStep
        ).step
        let resolvedWhere = try resolveMergedWhereFilters(
            widget: widget,
            namedQuery: axis.namedQuery,
            context: context
        )
        return CanonicalMetricRequest(
            project: resolvedProject,
            name: axis.metricName,
            window: axis.window,
            step: effectiveStep,
            aggregations: [axis.namedQuery.aggregation ?? .avg],
            whereFilters: resolvedWhere,
            groupBy: axis.groupBy,
            top: nil
        )
    }
}
