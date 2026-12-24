// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func compileSingleDiagramBinding(
        _ binding: DashboardDiagramBinding,
        index: Int,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardDiagramBindingExecution {
        if let formulaExpression = binding.formula, !formulaExpression.isEmpty {
            return try compileDiagramFormulaBinding(
                binding,
                formulaExpression: formulaExpression,
                index: index,
                widget: widget,
                context: context
            )
        }
        guard let queryName = binding.query, !queryName.isEmpty else {
            throw .invalidWidgetConfiguration(reason: "bindings[\(index)] must specify either query or formula")
        }
        return try compileDiagramQueryBinding(
            binding,
            queryName: queryName,
            index: index,
            widget: widget,
            context: context
        )
    }

    private struct DiagramNamedQueryTarget {
        let name: String
        let query: DashboardNamedQuery
    }

    private static func compileDiagramQueryBinding(
        _ binding: DashboardDiagramBinding,
        queryName: String,
        index: Int,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardDiagramBindingExecution {
        guard let namedQuery = context.document.queries[queryName] else {
            if context.document.formulas[queryName] != nil {
                throw .namedQueryIsFormula(name: queryName)
            }
            throw .missingNamedQuery(name: queryName)
        }
        let target = DiagramNamedQueryTarget(name: queryName, query: namedQuery)
        let effectiveSource = namedQuery.source ?? .metrics
        switch effectiveSource {
        case .metrics:
            return try compileDiagramMetricBinding(
                binding,
                namedQuery: target,
                index: index,
                widget: widget,
                context: context
            )
        case .logs:
            return try compileDiagramLogBinding(
                binding,
                namedQuery: target,
                index: index,
                widget: widget,
                context: context
            )
        }
    }

    private static func compileDiagramMetricBinding(
        _ binding: DashboardDiagramBinding,
        namedQuery target: DiagramNamedQueryTarget,
        index: Int,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardDiagramBindingExecution {
        let namedQuery = target.query
        let queryName = target.name
        try validateNamedMetricQuery(namedQuery)
        guard let metricName = namedQuery.metric?.trimmingCharacters(in: .whitespacesAndNewlines),
            !metricName.isEmpty
        else {
            throw .invalidDataSource(reason: "named metric query '\(queryName)' is missing a metric name")
        }
        let effectiveAggregation = binding.aggregation ?? namedQuery.aggregation ?? .avg
        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: namedQuery, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: namedQuery, context: context)
        let step = try resolveEffectiveStep(
            widget: widget,
            namedQuery: namedQuery,
            window: window,
            now: context.compiledAt
        )
        let resolvedWhere = try resolveMergedWhereFilters(widget: widget, namedQuery: namedQuery, context: context)
        let resolvedGroupBy = try validateGroupBy(namedQuery.groupBy)
        let resolvedTop = try resolveTop(widgetTop: nil, namedQueryTop: namedQuery.top)
        let request = CanonicalMetricRequest(
            project: resolvedProject,
            name: metricName,
            window: window,
            step: step,
            aggregations: [effectiveAggregation],
            whereFilters: resolvedWhere,
            groupBy: resolvedGroupBy,
            top: resolvedTop
        )
        return DashboardDiagramBindingExecution(
            bindingIndex: index,
            target: binding.target,
            label: binding.label,
            queryName: queryName,
            primaryRequest: .metric(request),
            unit: binding.unit,
            colourThresholds: binding.colourThresholds,
            aggregation: effectiveAggregation,
            resolvedProject: resolvedProject,
            resolvedWindow: window,
            resolvedWhere: resolvedWhere,
            resolvedStep: step
        )
    }

    private static func compileDiagramLogBinding(
        _ binding: DashboardDiagramBinding,
        namedQuery target: DiagramNamedQueryTarget,
        index: Int,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardDiagramBindingExecution {
        let namedQuery = target.query
        let queryName = target.name
        try validateNamedLogQuery(namedQuery)
        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: namedQuery, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: namedQuery, context: context)
        let rawSearch = DashboardVariableResolver.normalizeOptionalRawString(namedQuery.search)
        let resolvedSearch = try substituteOptionalString(rawSearch, context: context)
        let splitFilters = try resolveLogWhereFilters(widget: widget, namedQuery: namedQuery, context: context)
        let resolvedWhere = try resolveMergedWhereFilters(widget: widget, namedQuery: namedQuery, context: context)
        let logRequest = CanonicalLogRequest(
            project: resolvedProject,
            window: window,
            search: resolvedSearch,
            levels: namedQuery.levels,
            service: splitFilters.service,
            serverID: splitFilters.serverID,
            environment: splitFilters.environment,
            release: splitFilters.release,
            traceID: splitFilters.traceID,
            attributes: splitFilters.attributes,
            limit: nil
        )
        return DashboardDiagramBindingExecution(
            bindingIndex: index,
            target: binding.target,
            label: binding.label,
            queryName: queryName,
            primaryRequest: .log(logRequest),
            unit: binding.unit,
            colourThresholds: binding.colourThresholds,
            aggregation: .count,
            resolvedProject: resolvedProject,
            resolvedWindow: window,
            resolvedWhere: resolvedWhere
        )
    }

    private static func compileDiagramFormulaBinding(
        _ binding: DashboardDiagramBinding,
        formulaExpression: String,
        index: Int,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardDiagramBindingExecution {
        let syntheticWidget = DashboardWidget(
            position: widget.position,
            kind: .known(.stat),
            project: widget.project,
            range: widget.range,
            formula: formulaExpression,
            whereFilters: widget.whereFilters,
            aggregation: binding.aggregation,
            aggregationOrder: binding.aggregationOrder,
            step: widget.step,
            unit: binding.unit
        )
        let compiledState = try compileFormulaWidget(syntheticWidget, widgetType: .stat, context: context)
        guard case .executable(let execution) = compiledState,
            case .metricBatch(let batchRequest) = execution.primaryRequest,
            let formulaTarget = execution.formulaTarget
        else {
            throw .invalidFormula(reason: "bindings[\(index)] formula did not produce a batch request")
        }
        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: nil, context: context)
        let resolvedWhere = try resolveMergedWhereFilters(widget: widget, namedQuery: nil, context: context)
        return DashboardDiagramBindingExecution(
            bindingIndex: index,
            target: binding.target,
            label: binding.label,
            formulaExpression: formulaExpression,
            primaryRequest: execution.primaryRequest,
            formulaTarget: formulaTarget,
            unit: binding.unit,
            colourThresholds: binding.colourThresholds,
            aggregation: formulaTarget.effectiveAggregation,
            resolvedProject: resolvedProject,
            resolvedWindow: batchRequest.window,
            resolvedWhere: resolvedWhere,
            resolvedStep: batchRequest.step
        )
    }
}
