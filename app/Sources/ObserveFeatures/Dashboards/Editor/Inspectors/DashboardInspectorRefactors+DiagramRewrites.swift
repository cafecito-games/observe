// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    internal static func rewriteDiagramBindingReferences(
        in mutation: inout DashboardKnownWidgetMutation,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws {
        var updatedBindings = mutation.draft.bindings
        var bindingsChanged = false
        for bindingIndex in updatedBindings.indices {
            if rewriteWidgetQueryField, updatedBindings[bindingIndex].query == oldName {
                updatedBindings[bindingIndex].query = newName
                bindingsChanged = true
            }
            guard let bindingFormula = updatedBindings[bindingIndex].formula, !bindingFormula.isEmpty else {
                continue
            }
            let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                in: bindingFormula,
                from: oldName,
                to: newName
            )
            if rewritten != bindingFormula {
                updatedBindings[bindingIndex].formula = rewritten
                bindingsChanged = true
            }
        }
        if bindingsChanged {
            try mutation.setBindings(updatedBindings)
        }
    }
}
