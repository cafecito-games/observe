// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private struct CompiledTableColumn {
        let execution: DashboardTableColumnExecution
        let displayGroupDimensions: [String]
        let sortedGroupDimensions: [String]
    }

    private struct CompiledColumnsResult {
        let displayDimensions: [String]
        let columns: [DashboardTableColumnExecution]
        let declaredIDs: Set<String>
    }

    internal static func isValidTableColumnID(_ columnID: String) -> Bool {
        let bytes = Array(columnID.utf8)
        guard !bytes.isEmpty, bytes.count <= 64 else { return false }
        let first = bytes[0]
        let validFirst =
            (first >= UInt8(ascii: "a") && first <= UInt8(ascii: "z"))
            || (first >= UInt8(ascii: "0") && first <= UInt8(ascii: "9"))
        guard validFirst else { return false }
        return bytes.dropFirst().allSatisfy { byte in
            (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
                || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
                || byte == UInt8(ascii: "_")
                || byte == UInt8(ascii: "-")
        }
    }

    internal static func compileTableWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateTableWidgetUnsupportedFields(widget)
        guard !widget.columns.isEmpty else {
            throw .invalidWidgetConfiguration(reason: "table widget requires at least one column")
        }

        let resolvedLimit = try validateOptionalLimit(widget.limit)
        let rowLimit = resolvedLimit ?? DashboardWidget.defaultTableRowLimit
        let compiled = try compileAllTableColumns(widget: widget, context: context)
        let defaultSort = try resolveTableDefaultSort(
            widget.sort,
            columns: compiled.columns,
            declaredIDs: compiled.declaredIDs
        )
        let tablePlan = DashboardTableExecutionPlan(
            groupDimensions: compiled.displayDimensions,
            columns: compiled.columns,
            defaultSortColumnID: defaultSort.columnID,
            defaultSortDirection: defaultSort.direction,
            rowLimit: rowLimit
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: compiled.columns[0].requestKey,
                tablePlan: tablePlan
            )
        )
    }

    private static func compileAllTableColumns(
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> CompiledColumnsResult {
        var seenColumnIDs: Set<String> = []
        var canonicalDisplayDimensions: [String]?
        var canonicalSortedDimensions: [String]?
        var compiledColumns: [DashboardTableColumnExecution] = []
        compiledColumns.reserveCapacity(widget.columns.count)

        for column in widget.columns {
            guard isValidTableColumnID(column.id) else {
                throw .invalidWidgetConfiguration(reason: "invalid table column id '\(column.id)'")
            }
            guard seenColumnIDs.insert(column.id).inserted else {
                throw .invalidWidgetConfiguration(reason: "duplicate column id '\(column.id)'")
            }
            if let colourBy = column.colourBy {
                try validateColourThresholds(colourBy)
            }

            let compiled = try compileTableColumn(column, widget: widget, context: context)
            if let expectedSorted = canonicalSortedDimensions {
                guard compiled.sortedGroupDimensions == expectedSorted else {
                    let expectedText = expectedSorted.joined(separator: ", ")
                    let actualText = compiled.sortedGroupDimensions.joined(separator: ", ")
                    throw .invalidGroupBy(
                        reason: "table column '\(column.id)' groups by [\(actualText)], "
                            + "which does not match first column's group_by [\(expectedText)]"
                    )
                }
            } else {
                canonicalDisplayDimensions = compiled.displayGroupDimensions
                canonicalSortedDimensions = compiled.sortedGroupDimensions
            }
            compiledColumns.append(compiled.execution)
        }

        return CompiledColumnsResult(
            displayDimensions: canonicalDisplayDimensions ?? [],
            columns: compiledColumns,
            declaredIDs: seenColumnIDs
        )
    }

    private static func validateTableWidgetUnsupportedFields(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "table")
        if !widget.groupBy.isEmpty {
            throw .invalidGroupBy(
                reason: "group_by is not valid on a table widget; declare matching group_by on each column's queries"
            )
        }
        if let top = widget.top, top > 0 {
            throw .invalidNumericField(
                field: "top",
                reason: "top is not supported on table widgets; use limit to cap rendered rows"
            )
        }
        if widget.aggregation != nil {
            throw .invalidAggregation(
                reason: "agg is not valid on a table widget; set agg on individual columns or named queries"
            )
        }
        if DashboardVariableResolver.normalizeOptionalRawString(widget.unit) != nil {
            throw .invalidWidgetConfiguration(
                reason: "unit is not valid on a table widget; set unit on individual columns"
            )
        }
        if widget.sparkline {
            throw .invalidWidgetConfiguration(
                reason: "sparkline is not valid on a table widget; set sparkline on individual columns"
            )
        }
        if widget.colourBy != nil {
            throw .invalidWidgetConfiguration(
                reason: "colour_by is not valid on a table widget; set colour_by on individual columns"
            )
        }
        if widget.compare != nil {
            throw .invalidWidgetConfiguration(reason: "compare is not supported on table widgets")
        }
        if widget.threshold != nil {
            throw .invalidWidgetConfiguration(reason: "threshold is not supported on table widgets")
        }
        if widget.of != nil {
            throw .invalidWidgetConfiguration(reason: "of is not supported on table widgets")
        }
    }

    private static func compileTableColumn(
        _ column: DashboardTableColumn,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> CompiledTableColumn {
        let queryName = DashboardVariableResolver.normalizeOptionalRawString(column.query)
        let formulaText = DashboardVariableResolver.normalizeOptionalRawString(column.formula)

        if queryName != nil && formulaText != nil {
            throw .invalidDataSource(
                reason: "table column '\(column.id)' cannot specify both query and formula"
            )
        }
        if queryName == nil && formulaText == nil {
            throw .invalidDataSource(
                reason: "table column '\(column.id)' requires either query or formula"
            )
        }
        if column.aggregationOrder != nil && formulaText == nil {
            throw .invalidWidgetConfiguration(reason: "agg_order only applies to a formula column")
        }

        if let queryName {
            return try compileTableQueryColumn(column, queryName: queryName, widget: widget, context: context)
        }
        return try compileTableFormulaColumn(column, formulaText: formulaText ?? "", widget: widget, context: context)
    }

    private struct ResolvedTableQuery {
        let query: DashboardNamedQuery
        let metricName: String
        let sortedGroupBy: [String]
    }

    private static func resolveValidatedTableQuery(
        queryName: String,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedTableQuery {
        guard let namedQuery = context.document.queries[queryName] else {
            if context.document.formulas[queryName] != nil {
                throw .namedQueryIsFormula(name: queryName)
            }
            throw .missingNamedQuery(name: queryName)
        }
        guard (namedQuery.source ?? .metrics) == .metrics else {
            throw .invalidDataSource(
                reason: "table column requires a metric query, but '\(queryName)' has source logs"
            )
        }
        try validateNamedMetricQuery(namedQuery)
        if let queryTop = namedQuery.top, queryTop > 0 {
            throw .invalidNumericField(
                field: "top",
                reason: "table column query '\(queryName)' must not set top; set limit on the table widget instead"
            )
        }
        guard let metricName = namedQuery.metric?.trimmingCharacters(in: .whitespacesAndNewlines),
            !metricName.isEmpty
        else {
            throw .invalidDataSource(reason: "named metric query '\(queryName)' is missing a metric name")
        }
        guard !namedQuery.groupBy.isEmpty else {
            throw .invalidGroupBy(reason: "table column query '\(queryName)' must declare group_by dimensions")
        }
        let sortedGroupBy = try validateGroupBy(namedQuery.groupBy)
        return ResolvedTableQuery(query: namedQuery, metricName: metricName, sortedGroupBy: sortedGroupBy)
    }

    private static func compileTableQueryColumn(
        _ column: DashboardTableColumn,
        queryName: String,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> CompiledTableColumn {
        let resolved = try resolveValidatedTableQuery(queryName: queryName, context: context)
        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: resolved.query, context: context)
        let window = try resolveEffectiveWindow(widget: widget, namedQuery: resolved.query, context: context)
        let effectiveStep = try resolveEffectiveStep(
            widget: widget,
            namedQuery: resolved.query,
            window: window,
            now: context.compiledAt
        )
        let explicitStep = try parseExplicitStepOverride(widget: widget, namedQuery: resolved.query)
        let resolvedWhere = try resolveMergedWhereFilters(widget: widget, namedQuery: resolved.query, context: context)
        let effectiveAggregation = column.aggregation ?? resolved.query.aggregation ?? .avg
        let metricRequest = CanonicalMetricRequest(
            project: resolvedProject,
            name: resolved.metricName,
            window: window,
            step: effectiveStep,
            aggregations: [effectiveAggregation],
            whereFilters: resolvedWhere,
            groupBy: resolved.sortedGroupBy,
            top: nil
        )
        let execution = DashboardTableColumnExecution(
            id: column.id,
            label: column.effectiveLabel,
            requestKey: .metric(metricRequest),
            formulaTarget: nil,
            effectiveAggregation: effectiveAggregation,
            explicitStep: explicitStep,
            unit: column.unit,
            sparkline: column.sparkline,
            colourBy: column.colourBy
        )
        return CompiledTableColumn(
            execution: execution,
            displayGroupDimensions: resolved.query.groupBy,
            sortedGroupDimensions: resolved.sortedGroupBy
        )
    }

    private static func compileTableFormulaColumn(
        _ column: DashboardTableColumn,
        formulaText: String,
        widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> CompiledTableColumn {
        let trimmedFormula = formulaText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedFormula.isEmpty else {
            throw .invalidFormula(reason: "formula expression must not be empty")
        }

        let graph = try resolveAndValidateFormulaGraph(expressionText: trimmedFormula, context: context)
        for leafName in graph.leafQueryNames where context.document.queries[leafName]?.source == .logs {
            throw .invalidDataSource(
                reason: "table formula column requires metric queries, but '\(leafName)' has source logs"
            )
        }

        let leaves = try resolveAndValidateFormulaLeaves(
            leafNames: graph.leafQueryNames,
            widget: widget,
            widgetType: .table,
            context: context
        )
        guard !leaves.groupedDimensions.isEmpty else {
            throw .invalidGroupBy(
                reason: "table formula column '\(column.id)' must reference at least one grouped query"
            )
        }
        let sortedGroupBy = try validateGroupBy(leaves.groupedDimensions)
        let built = try buildTableFormulaBatch(column: column, graph: graph, leaves: leaves)

        let execution = DashboardTableColumnExecution(
            id: column.id,
            label: column.effectiveLabel,
            requestKey: .metricBatch(built.request),
            formulaTarget: built.target,
            effectiveAggregation: column.aggregation ?? .avg,
            explicitStep: nil,
            unit: column.unit,
            sparkline: column.sparkline,
            colourBy: column.colourBy
        )
        return CompiledTableColumn(
            execution: execution,
            displayGroupDimensions: leaves.groupedDimensions,
            sortedGroupDimensions: sortedGroupBy
        )
    }

    private static func buildTableFormulaBatch(
        column: DashboardTableColumn,
        graph: ResolvedFormulaGraph,
        leaves: ResolvedFormulaLeaves
    ) throws(DashboardPlanningError) -> (request: CanonicalMetricBatchRequest, target: DashboardFormulaTarget) {
        let primarySpec = FormulaOutputSemanticSpec(
            expression: graph.targetExpression,
            output: .scalar,
            aggregation: column.aggregation,
            aggregationOrder: column.aggregationOrder,
            top: nil,
            compare: nil
        )
        let sparklineSpec: FormulaOutputSemanticSpec? =
            column.sparkline
            ? FormulaOutputSemanticSpec(
                expression: graph.targetExpression,
                output: .series,
                aggregation: column.aggregation,
                aggregationOrder: nil,
                top: nil,
                compare: nil
            )
            : nil

        return try buildBatchTarget(
            SingleWidgetBatchInput(
                graph: graph,
                leaves: leaves,
                primarySpec: primarySpec,
                sparklineSpec: sparklineSpec,
                comparisonOffsetSeconds: nil,
                effectiveAggregation: column.aggregation ?? .avg,
                resolvedTop: nil,
                comparisonOffset: nil,
                annotations: []
            )
        )
    }

    private static func parseExplicitStepOverride(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) -> TimeInterval? {
        let rawStep =
            DashboardVariableResolver.normalizeOptionalRawString(widget.step)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.step)
        guard let rawStep else { return nil }
        guard let seconds = DashboardDurationParser.parsePositiveDuration(rawStep) else {
            throw .invalidDuration(field: "step", rawValue: rawStep)
        }
        return seconds
    }

    private static func resolveTableDefaultSort(
        _ sort: DashboardTableSort?,
        columns: [DashboardTableColumnExecution],
        declaredIDs: Set<String>
    ) throws(DashboardPlanningError) -> (columnID: String, direction: DashboardTableSortDirection) {
        guard let sort else {
            return (columns[0].id, DashboardTableSort.defaultDirection)
        }
        guard isValidTableColumnID(sort.column) else {
            throw .invalidWidgetConfiguration(reason: "invalid sort.column '\(sort.column)'")
        }
        guard declaredIDs.contains(sort.column) else {
            throw .invalidWidgetConfiguration(
                reason: "sort.column '\(sort.column)' does not match any declared column id"
            )
        }
        return (sort.column, sort.effectiveDirection)
    }
}
