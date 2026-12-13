// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    @ViewBuilder
    internal func tableSection(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorSectionCard(
            title: "Table Columns & Sort",
            subtitle: "Configure ordered grouped metric or formula columns and default sort."
        ) {
            tableColumnsList(widget: widget, allDiagnostics: allDiagnostics)
            tableSortControls(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    @ViewBuilder
    private func tableColumnsList(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Columns",
            hint: "Every column must share the same group_by dimensions.",
            isHighlighted: isFocused(.columns),
            diagnostics: diagnostics(for: .columns, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ForEach(Array(widget.columns.enumerated()), id: \.element.id) { index, column in
                    tableColumnCard(
                        column: column,
                        index: index,
                        totalCount: widget.columns.count,
                        widget: widget
                    )
                }

                Button {
                    addTableColumn(to: widget)
                } label: {
                    Label("Add Column", systemImage: "plus.circle")
                        .font(ObserveTypography.body)
                }
                .buttonStyle(.bordered)
                .accessibilityLabel("Add table column")
            }
        }
    }

    @ViewBuilder
    private func tableSortControls(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Default Sort",
            hint: "Defaults to the first column descending when omitted.",
            isHighlighted: isFocused(.sort),
            diagnostics: diagnostics(for: .sort, in: allDiagnostics)
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                tableSortColumnPicker(widget: widget)
                if let sort = widget.sort {
                    tableSortDirectionPicker(sort: sort)
                }
            }
        }
    }

    private func tableSortColumnPicker(widget: DashboardWidgetDraft) -> some View {
        Picker(
            "Sort Column",
            selection: Binding<String>(
                get: { widget.sort?.column ?? "" },
                set: { selectedColumn in
                    mutateWidget { mutation in
                        if selectedColumn.isEmpty {
                            try mutation.setSort(nil)
                        } else {
                            let updated = DashboardTableSortDraft(
                                column: selectedColumn,
                                direction: widget.sort?.direction,
                                rawObject: widget.sort?.rawObject
                            )
                            try mutation.setSort(updated)
                        }
                    }
                }
            )
        ) {
            Text("First column (default)").tag("")
            ForEach(widget.columns) { column in
                Text(column.label ?? column.columnID).tag(column.columnID)
            }
        }
    }

    private func tableSortDirectionPicker(sort: DashboardTableSortDraft) -> some View {
        Picker(
            "Direction",
            selection: Binding<DashboardTableSortDirection>(
                get: { sort.direction ?? .desc },
                set: { newDirection in
                    mutateWidget { mutation in
                        let updated = DashboardTableSortDraft(
                            column: sort.column,
                            direction: newDirection,
                            rawObject: sort.rawObject
                        )
                        try mutation.setSort(updated)
                    }
                }
            )
        ) {
            Text("Descending").tag(DashboardTableSortDirection.desc)
            Text("Ascending").tag(DashboardTableSortDirection.asc)
        }
        .pickerStyle(.segmented)
    }

    internal func firstGroupedMetricQueryName() -> String? {
        session.draft.queries
            .filter { ($0.source ?? .metrics) == .metrics && !$0.groupBy.isEmpty }
            .sorted { $0.name < $1.name }
            .first?.name
    }

    private func addTableColumn(to widget: DashboardWidgetDraft) {
        let existingIDs = Set(widget.columns.map(\.columnID))
        var candidateIndex = widget.columns.count + 1
        var newID = "col_\(candidateIndex)"
        while existingIDs.contains(newID) {
            candidateIndex += 1
            newID = "col_\(candidateIndex)"
        }
        let newColumn = DashboardTableColumnDraft(
            columnID: newID,
            label: "Column \(candidateIndex)",
            query: firstGroupedMetricQueryName()
        )
        var updated = widget.columns
        updated.append(newColumn)
        mutateWidget { try $0.setColumns(updated) }
    }

    internal func removeTableColumn(in widget: DashboardWidgetDraft, at index: Int) {
        guard widget.columns.indices.contains(index) else { return }
        var updated = widget.columns
        let removed = updated.remove(at: index)
        mutateWidget { mutation in
            try mutation.setColumns(updated)
            if mutation.widget.sort?.column == removed.columnID {
                try mutation.setSort(nil)
            }
        }
    }

    internal func moveTableColumn(in widget: DashboardWidgetDraft, from index: Int, delta: Int) {
        let target = index + delta
        guard widget.columns.indices.contains(index), widget.columns.indices.contains(target) else {
            return
        }
        var updated = widget.columns
        let item = updated.remove(at: index)
        updated.insert(item, at: target)
        mutateWidget { try $0.setColumns(updated) }
    }

    internal func updateTableColumn(
        in widget: DashboardWidgetDraft,
        at index: Int,
        _ mutate: (inout DashboardTableColumnDraft) -> Void
    ) {
        guard widget.columns.indices.contains(index) else { return }
        var updated = widget.columns
        mutate(&updated[index])
        mutateWidget { try $0.setColumns(updated) }
    }

    internal func setTableColumnFormulaMode(
        in widget: DashboardWidgetDraft,
        at index: Int,
        useFormula: Bool
    ) {
        updateTableColumn(in: widget, at: index) { column in
            if useFormula {
                column.query = nil
                if column.formula == nil {
                    column.formula = session.draft.formulas.first?.name ?? ""
                }
            } else {
                column.formula = nil
                column.aggregationOrder = nil
                if column.query == nil {
                    column.query = firstGroupedMetricQueryName()
                }
            }
        }
    }

    internal func setTableColumnFormulaText(
        in widget: DashboardWidgetDraft,
        at index: Int,
        text: String
    ) {
        updateTableColumn(in: widget, at: index) { column in
            column.query = nil
            column.formula = text
        }
    }

    internal func setTableColumnThresholds(
        in widget: DashboardWidgetDraft,
        at index: Int,
        thresholds: DashboardColourThresholdsDraft?
    ) {
        updateTableColumn(in: widget, at: index) { column in
            column.colourBy = thresholds
        }
    }
}
