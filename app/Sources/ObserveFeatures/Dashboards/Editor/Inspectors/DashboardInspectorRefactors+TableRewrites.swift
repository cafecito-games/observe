// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    static func rewriteTableColumnReferences(
        in mutation: inout DashboardKnownWidgetMutation,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws {
        guard !mutation.widget.columns.isEmpty else { return }
        var updatedColumns = mutation.widget.columns
        var didChangeColumns = false
        for columnIndex in updatedColumns.indices {
            var column = updatedColumns[columnIndex]
            if rewriteWidgetQueryField, column.query == oldName {
                column.query = newName
                column.rawObject["query"] = .string(newName)
                didChangeColumns = true
            }
            if let columnFormula = column.formula, !columnFormula.isEmpty {
                let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                    in: columnFormula,
                    from: oldName,
                    to: newName
                )
                if rewritten != columnFormula {
                    column.formula = rewritten
                    column.rawObject["formula"] = .string(rewritten)
                    didChangeColumns = true
                }
            }
            updatedColumns[columnIndex] = column
        }
        if didChangeColumns {
            try mutation.setColumns(updatedColumns)
        }
    }
}
