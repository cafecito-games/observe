// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic builder joining metric and formula columns by their full shared group key,
/// sorting rows numerically with deterministic ties, enforcing post-sort limits, and computing drill-down scopes.
public enum TableWidgetPresentationBuilder: Sendable {
    internal struct ExtractedColumnCell {
        let value: Double?
        let formattedText: String?
        let severity: ObserveSeverity
        let sparklineSegments: [ObserveChartLineSegment]
    }

    internal struct EvaluatedColumn {
        let presentation: TableColumnPresentation
        let cellsByKey: [String: ExtractedColumnCell]
        let dimensionsByKey: [String: [String: String]]
    }

    internal struct ColumnEvaluationContext {
        let plan: DashboardTableExecutionPlan
        let resolvedWindow: DashboardAbsoluteWindow?
        let locale: Locale
    }

    /// Computes a deterministic canonical join key across sorted `(dimension, value)` pairs.
    public static func canonicalJoinKey(for labels: [String: String], dimensions: [String]) -> String {
        dimensions.sorted().map { dimension in
            "\(dimension)=\(labels[dimension] ?? "")"
        }.joined(separator: "\u{0000}")
    }

    /// Builds a scoped ``MetricScope`` preserving all row dimensions, or returns `nil` fail-closed
    /// when any row dimension value is missing or whitespace-only.
    public static func makeDrillDownScope(
        for request: CanonicalMetricRequest,
        explicitStep: TimeInterval?,
        rowDimensions: [String: String],
        groupDimensions: [String]
    ) -> MetricScope? {
        guard !groupDimensions.isEmpty else { return nil }
        var mergedWhere: [String: String] = [:]
        for filter in request.whereFilters {
            mergedWhere[filter.key] = filter.value
        }
        for dimension in groupDimensions {
            guard let rawValue = rowDimensions[dimension],
                !rawValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            else { return nil }
            mergedWhere[dimension] = rawValue
        }
        return MetricScope(
            project: request.project,
            metricName: request.name,
            timeRange: request.window.timeRange,
            aggregations: request.aggregations,
            groupBy: [],
            whereFilters: mergedWhere,
            topK: nil,
            stepOverride: explicitStep
        )
    }

    /// Builds a complete ``TableWidgetPresentation`` from projected runtime table data.
    public static func build(
        widget _: DashboardWidget,
        document _: DashboardDocument,
        widgetPlan _: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        sortOverride: TableSortState? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<TableWidgetPresentation> {
        guard case .metricTable(let plan, let columnData) = data else {
            return .dataError(
                title: "Unavailable table data",
                message: "Expected grouped metric table data for this widget."
            )
        }
        guard !plan.columns.isEmpty else {
            return .dataError(
                title: "Invalid table configuration",
                message: "Table widget requires at least one column."
            )
        }

        let evalContext = ColumnEvaluationContext(plan: plan, resolvedWindow: resolvedWindow, locale: locale)
        let evaluatedColumns = columnData.map { evaluateColumn($0, context: evalContext) }

        if let dataError = allColumnsDataError(evaluatedColumns) {
            return .dataError(title: "Incompatible table series", message: dataError)
        }

        let joinedDimensions = collectJoinedRowDimensions(from: evaluatedColumns)
        let hasAnyError = evaluatedColumns.contains { $0.presentation.status.isError }
        let hasAnyLoading = evaluatedColumns.contains { $0.presentation.status == .loading }
        if joinedDimensions.isEmpty && !hasAnyError && !hasAnyLoading {
            return .empty(title: "No table rows", subtitle: "No grouped metric data in this time range.")
        }

        return .loaded(
            buildLoadedPresentation(
                plan: plan,
                evaluatedColumns: evaluatedColumns,
                joinedDimensions: joinedDimensions,
                sortOverride: sortOverride
            )
        )
    }

    private static func allColumnsDataError(_ columns: [EvaluatedColumn]) -> String? {
        let allDataErrors = columns.allSatisfy { column in
            if case .dataError = column.presentation.status { return true }
            return false
        }
        guard allDataErrors else { return nil }
        return columns.first?.presentation.status.errorMessage
    }

    private static func buildLoadedPresentation(
        plan: DashboardTableExecutionPlan,
        evaluatedColumns: [EvaluatedColumn],
        joinedDimensions: [String: [String: String]],
        sortOverride: TableSortState?
    ) -> TableWidgetPresentation {
        let activeSort = resolveActiveSort(sortOverride: sortOverride, plan: plan)
        let columnPresentations = evaluatedColumns.map(\.presentation)
        let rowTargetColumn = resolveRowDrillDownColumn(activeSort: activeSort, columns: columnPresentations)
        let assembledRows = assembleRows(
            joinedDimensions: joinedDimensions,
            evaluatedColumns: evaluatedColumns,
            plan: plan,
            rowTargetColumn: rowTargetColumn
        )
        let sortedRows = sortRows(assembledRows, by: activeSort)
        let visibleRows = Array(sortedRows.prefix(max(1, plan.rowLimit)))
        let truncationSummary: String? =
            sortedRows.count > visibleRows.count
            ? "Showing \(visibleRows.count) of \(sortedRows.count) rows"
            : nil
        let partialFailureSummary = buildPartialFailureSummary(columns: columnPresentations)

        return TableWidgetPresentation(
            groupDimensions: plan.groupDimensions,
            groupHeaderLabel: plan.groupDimensions.joined(separator: " / "),
            columns: columnPresentations,
            rows: visibleRows,
            totalRowCount: sortedRows.count,
            rowLimit: plan.rowLimit,
            activeSort: activeSort,
            severity: computeHighestSeverity(in: visibleRows),
            subtitle: buildSubtitle(plan: plan, visibleCount: visibleRows.count, totalCount: sortedRows.count),
            truncationSummary: truncationSummary,
            partialFailureSummary: partialFailureSummary,
            accessibilitySummary: buildAccessibilitySummary(
                visibleCount: visibleRows.count,
                totalCount: sortedRows.count,
                columnCount: evaluatedColumns.count,
                partialFailureSummary: partialFailureSummary
            )
        )
    }

    private static func collectJoinedRowDimensions(
        from columns: [EvaluatedColumn]
    ) -> [String: [String: String]] {
        var joined: [String: [String: String]] = [:]
        for column in columns where column.presentation.status == .loaded {
            for (joinKey, dimensions) in column.dimensionsByKey where joined[joinKey] == nil {
                joined[joinKey] = dimensions
            }
        }
        return joined
    }

    private static func resolveActiveSort(
        sortOverride: TableSortState?,
        plan: DashboardTableExecutionPlan
    ) -> TableSortState {
        if let sortOverride {
            switch sortOverride.key {
            case .groupLabel:
                return sortOverride
            case .column(let columnID):
                if plan.columns.contains(where: { $0.id == columnID }) {
                    return sortOverride
                }
            }
        }
        return TableSortState(key: .column(plan.defaultSortColumnID), direction: plan.defaultSortDirection)
    }

    private static func resolveRowDrillDownColumn(
        activeSort: TableSortState,
        columns: [TableColumnPresentation]
    ) -> TableColumnPresentation? {
        if case .column(let sortColumnID) = activeSort.key {
            if let sortColumn = columns.first(where: { $0.id == sortColumnID && $0.drillDownRequest != nil }) {
                return sortColumn
            }
        }
        return columns.first { $0.drillDownRequest != nil }
    }
}

extension TableWidgetPresentationBuilder {
    static func assembleRows(
        joinedDimensions: [String: [String: String]],
        evaluatedColumns: [EvaluatedColumn],
        plan: DashboardTableExecutionPlan,
        rowTargetColumn: TableColumnPresentation?
    ) -> [TableRowPresentation] {
        joinedDimensions.map { joinKey, dimensions in
            assembleSingleRow(
                joinKey: joinKey,
                dimensions: dimensions,
                evaluatedColumns: evaluatedColumns,
                plan: plan,
                rowTargetColumn: rowTargetColumn
            )
        }
    }

    private static func assembleSingleRow(
        joinKey: String,
        dimensions: [String: String],
        evaluatedColumns: [EvaluatedColumn],
        plan: DashboardTableExecutionPlan,
        rowTargetColumn: TableColumnPresentation?
    ) -> TableRowPresentation {
        let orderedPairs = plan.groupDimensions.map {
            TableDimensionLabel(dimension: $0, value: dimensions[$0] ?? "")
        }
        let primaryLabel = orderedPairs.first?.value ?? joinKey
        let displayLabel = orderedPairs.count == 1 ? primaryLabel : orderedPairs.map(\.value).joined(separator: " · ")
        let rowDrillDownScope = rowTargetColumn?.drillDownRequest.flatMap { request in
            makeDrillDownScope(
                for: request,
                explicitStep: rowTargetColumn?.explicitStep,
                rowDimensions: dimensions,
                groupDimensions: plan.groupDimensions
            )
        }
        let cells = evaluatedColumns.map { evaluated in
            makeTableCell(
                evaluated: evaluated,
                joinKey: joinKey,
                dimensions: dimensions,
                groupDimensions: plan.groupDimensions,
                fallbackScope: rowDrillDownScope
            )
        }
        return TableRowPresentation(
            canonicalJoinKey: joinKey,
            primaryLabel: primaryLabel,
            secondaryLabels: Array(orderedPairs.dropFirst()),
            dimensions: dimensions,
            displayLabel: displayLabel,
            cells: cells,
            rowDrillDownScope: rowDrillDownScope
        )
    }

    private static func makeTableCell(
        evaluated: EvaluatedColumn,
        joinKey: String,
        dimensions: [String: String],
        groupDimensions: [String],
        fallbackScope: MetricScope?
    ) -> TableCellPresentation {
        let columnPres = evaluated.presentation
        let cellValue = resolveCellValue(evaluated: evaluated, joinKey: joinKey)
        let drillDownScope: MetricScope?
        if let columnRequest = columnPres.drillDownRequest {
            drillDownScope = makeDrillDownScope(
                for: columnRequest,
                explicitStep: columnPres.explicitStep,
                rowDimensions: dimensions,
                groupDimensions: groupDimensions
            )
        } else {
            drillDownScope = fallbackScope
        }
        return TableCellPresentation(
            id: "\(joinKey)|\(columnPres.id)",
            columnID: columnPres.id,
            columnLabel: columnPres.label,
            value: cellValue,
            drillDownScope: drillDownScope
        )
    }

    private static func resolveCellValue(evaluated: EvaluatedColumn, joinKey: String) -> TableCellValue {
        switch evaluated.presentation.status {
        case .loaded:
            guard let extracted = evaluated.cellsByKey[joinKey],
                let numericValue = extracted.value,
                let formatted = extracted.formattedText
            else { return .missing }
            return .numeric(
                value: numericValue,
                formattedText: formatted,
                severity: extracted.severity,
                sparklineSegments: extracted.sparklineSegments
            )
        case .loading:
            return .loading
        case .failed(let message), .dataError(let message):
            return .columnError(message: message)
        case .serverSupportRequired(let feature):
            return .serverSupportRequired(feature)
        }
    }

    static func sortRows(
        _ rows: [TableRowPresentation],
        by sortState: TableSortState
    ) -> [TableRowPresentation] {
        rows.sorted { lhs, rhs in
            switch sortState.key {
            case .groupLabel:
                if lhs.displayLabel != rhs.displayLabel {
                    return sortState.direction == .asc
                        ? lhs.displayLabel < rhs.displayLabel
                        : lhs.displayLabel > rhs.displayLabel
                }
                return lhs.canonicalJoinKey < rhs.canonicalJoinKey

            case .column(let columnID):
                let lhsNumeric = lhs.cells.first { $0.columnID == columnID }?.value.numericSortValue
                let rhsNumeric = rhs.cells.first { $0.columnID == columnID }?.value.numericSortValue
                switch (lhsNumeric, rhsNumeric) {
                case (.some(let left), .some(let right)) where left != right:
                    return sortState.direction == .desc ? left > right : left < right
                case (.some, .none):
                    return true
                case (.none, .some):
                    return false
                default:
                    return lhs.displayLabel != rhs.displayLabel
                        ? lhs.displayLabel < rhs.displayLabel
                        : lhs.canonicalJoinKey < rhs.canonicalJoinKey
                }
            }
        }
    }
}
