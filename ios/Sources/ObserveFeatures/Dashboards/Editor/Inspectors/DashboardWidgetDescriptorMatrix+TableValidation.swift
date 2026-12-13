// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    private struct TableValidationContext {
        let queriesByName: [String: DashboardNamedQueryDraft]
        let formulaNames: Set<String>
        let referenceIndex: DashboardInspectorReferenceIndex
    }

    internal static func validateTableRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        validateTableUnsupportedWidgetFields(widget, into: &diagnostics)
        if widget.columns.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "columns", message: "Table widget requires at least one column.")
            )
        }

        let context = TableValidationContext(
            queriesByName: Dictionary(uniqueKeysWithValues: draft.queries.map { ($0.name, $0) }),
            formulaNames: Set(draft.formulas.map(\.name)),
            referenceIndex: referenceIndex
        )
        var loopState = ColumnLoopState()

        for (index, column) in widget.columns.enumerated() {
            validateSingleTableColumn(
                column: column,
                index: index,
                context: context,
                state: &loopState,
                into: &diagnostics
            )
        }
        if let sort = widget.sort {
            validateTableSort(sort, seenIDs: loopState.seenIDs, into: &diagnostics)
        }
    }

    private struct ColumnLoopState {
        var seenIDs: Set<String> = []
        var firstSortedGroupBy: [String]?
    }

    private static func validateSingleTableColumn(
        column: DashboardTableColumnDraft,
        index: Int,
        context: TableValidationContext,
        state: inout ColumnLoopState,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let prefix = "columns[\(index)]"
        validateTableColumnID(column.columnID, prefix: prefix, seenIDs: &state.seenIDs, into: &diagnostics)
        let queryName = column.query?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let formulaText = column.formula?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let hasQuery = !queryName.isEmpty
        let hasFormula = !formulaText.isEmpty

        validateColumnSourceFlags(
            hasQuery: hasQuery,
            hasFormula: hasFormula,
            column: column,
            prefix: prefix,
            into: &diagnostics
        )
        if let colourBy = column.colourBy {
            validateTableColumnColourBy(colourBy, prefix: prefix, into: &diagnostics)
        }

        let resolved: (field: String, dims: [String]?)
        if hasQuery && !hasFormula {
            let field = "\(prefix).query"
            let dims = validateTableQueryColumn(
                queryName: queryName,
                field: field,
                context: context,
                into: &diagnostics
            )
            resolved = (field, dims)
        } else if hasFormula && !hasQuery {
            let field = "\(prefix).formula"
            let dims = validateTableFormulaColumn(
                formulaText: formulaText,
                field: field,
                context: context,
                into: &diagnostics
            )
            resolved = (field, dims)
        } else {
            return
        }

        if let sortedDims = resolved.dims {
            checkSharedGroupBy(
                sortedDims,
                field: resolved.field,
                firstSortedGroupBy: &state.firstSortedGroupBy,
                into: &diagnostics
            )
        }
    }

    private static func validateColumnSourceFlags(
        hasQuery: Bool,
        hasFormula: Bool,
        column: DashboardTableColumnDraft,
        prefix: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if hasQuery && hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Column cannot specify both query and formula."
                )
            )
        } else if !hasQuery && !hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Column requires either a named query or formula."
                )
            )
        }
        if column.aggregationOrder != nil && !hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).agg_order",
                    message: "Aggregation order only applies to a formula column."
                )
            )
        }
    }

    private static func checkSharedGroupBy(
        _ sortedDims: [String],
        field: String,
        firstSortedGroupBy: inout [String]?,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let expected = firstSortedGroupBy else {
            firstSortedGroupBy = sortedDims
            return
        }
        guard sortedDims != expected else { return }
        diagnostics.append(
            DashboardInspectorDiagnostic(
                field: field,
                message: "Column groups by [\(sortedDims.joined(separator: ", "))], "
                    + "which does not match first column's group_by [\(expected.joined(separator: ", "))]."
            )
        )
    }

    private static func validateTableSort(
        _ sort: DashboardTableSortDraft,
        seenIDs: Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if sort.column.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "sort.column", message: "Sort column is required.")
            )
        } else if !DashboardQueryPlanner.isValidTableColumnID(sort.column) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "sort.column", message: "Invalid sort column id '\(sort.column)'.")
            )
        } else if !seenIDs.contains(sort.column) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "sort.column",
                    message: "Sort column '\(sort.column)' does not match any declared column id."
                )
            )
        }
    }

    private static func appendDiagnostic(
        _ field: String,
        _ message: String,
        to diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        diagnostics.append(DashboardInspectorDiagnostic(field: field, message: message))
    }

    private static func validateTableUnsupportedWidgetFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if !widget.groupBy.isEmpty {
            appendDiagnostic(
                "group_by", "Group by is not valid on a table widget; declare matching group_by on column queries.",
                to: &diagnostics
            )
        }
        if (widget.top ?? 0) > 0 {
            appendDiagnostic(
                "top", "Top is not supported on table widgets; use limit to cap rendered rows.", to: &diagnostics
            )
        }
        if widget.aggregation != nil {
            appendDiagnostic("agg", "Aggregation must be set on individual columns.", to: &diagnostics)
        }
        if !(widget.unit?.isEmpty ?? true) {
            appendDiagnostic("unit", "Unit must be set on individual columns.", to: &diagnostics)
        }
        if widget.sparkline {
            appendDiagnostic("sparkline", "Sparkline must be set on individual columns.", to: &diagnostics)
        }
        if widget.colourBy != nil {
            appendDiagnostic("colour_by", "Colour thresholds must be set on individual columns.", to: &diagnostics)
        }
    }

    private static func validateTableColumnID(
        _ columnID: String,
        prefix: String,
        seenIDs: inout Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if columnID.isEmpty {
            diagnostics.append(DashboardInspectorDiagnostic(field: "\(prefix).id", message: "Column id is required."))
        } else if !DashboardQueryPlanner.isValidTableColumnID(columnID) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).id",
                    message: "Invalid column id '\(columnID)' (use lowercase letters, digits, _ or -)."
                )
            )
        } else if !seenIDs.insert(columnID).inserted {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "\(prefix).id", message: "Duplicate column id '\(columnID)'.")
            )
        }
    }

    private static func validateTableColumnColourBy(
        _ colourBy: DashboardColourThresholdsDraft,
        prefix: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasAny =
            colourBy.warnAbove != nil
            || colourBy.criticalAbove != nil
            || colourBy.warnBelow != nil
            || colourBy.criticalBelow != nil
        guard hasAny else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).colour_by",
                    message: "Colour thresholds must set at least one bound."
                )
            )
            return
        }
        if let warnAbove = colourBy.warnAbove, let critAbove = colourBy.criticalAbove, critAbove < warnAbove {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).colour_by",
                    message: "critical_above must be greater than or equal to warn_above."
                )
            )
        }
        if let warnBelow = colourBy.warnBelow, let critBelow = colourBy.criticalBelow, critBelow > warnBelow {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).colour_by",
                    message: "critical_below must be less than or equal to warn_below."
                )
            )
        }
    }

    private static func validateTableQueryColumn(
        queryName: String,
        field: String,
        context: TableValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String]? {
        guard let namedQuery = context.queriesByName[queryName] else {
            let message =
                context.formulaNames.contains(queryName)
                ? "'\(queryName)' is a formula, not a query; use formula instead."
                : "References undeclared query '\(queryName)'."
            diagnostics.append(DashboardInspectorDiagnostic(field: field, message: message))
            return nil
        }
        if namedQuery.source == .logs {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "Table column requires a metric query, but '\(queryName)' has source logs."
                )
            )
            return nil
        }
        if let top = namedQuery.top, top > 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "Table column query '\(queryName)' must not set top; set limit on the table widget."
                )
            )
        }
        guard !namedQuery.groupBy.isEmpty else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "Table column query '\(queryName)' must declare group_by dimensions."
                )
            )
            return nil
        }
        return Array(Set(namedQuery.groupBy)).sorted()
    }

    private static func validateTableFormulaColumn(
        formulaText: String,
        field: String,
        context: TableValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String]? {
        let analysis = DashboardFormulaLinter.analyze(
            formulaText,
            symbols: context.referenceIndex.formulaSymbols
        )
        for diagnostic in analysis.diagnostics {
            appendDiagnostic(field, diagnostic.message, to: &diagnostics)
        }
        guard analysis.diagnostics.isEmpty else { return nil }
        return resolveTableFormulaLeavesGroupBy(
            leafQueries: analysis.resolvedLeafQueries,
            field: field,
            queriesByName: context.queriesByName,
            into: &diagnostics
        )
    }

    private static func resolveTableFormulaLeavesGroupBy(
        leafQueries: [String],
        field: String,
        queriesByName: [String: DashboardNamedQueryDraft],
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String]? {
        var groupedSet: [String]?
        var hasLogLeaf = false
        for leafName in leafQueries {
            guard let namedQuery = queriesByName[leafName] else { continue }
            if namedQuery.source == .logs {
                hasLogLeaf = true
                appendDiagnostic(
                    field, "Table formula column requires metric queries, but '\(leafName)' has source logs.",
                    to: &diagnostics
                )
                continue
            }
            if let top = namedQuery.top, top > 0 {
                appendDiagnostic(
                    field, "Formula query '\(leafName)' must not set top; set limit on the table widget.",
                    to: &diagnostics
                )
            }
            if !namedQuery.groupBy.isEmpty {
                let normalized = Array(Set(namedQuery.groupBy)).sorted()
                if let existing = groupedSet, existing != normalized {
                    appendDiagnostic(field, "Queries feeding formula group by different dimensions.", to: &diagnostics)
                    return nil
                }
                groupedSet = normalized
            }
        }
        if !hasLogLeaf && groupedSet == nil {
            appendDiagnostic(
                field, "Table formula column must reference at least one grouped metric query.", to: &diagnostics
            )
            return nil
        }
        return hasLogLeaf ? nil : groupedSet
    }
}
