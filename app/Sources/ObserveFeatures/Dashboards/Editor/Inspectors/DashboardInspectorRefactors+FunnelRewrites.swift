// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    internal static func rewriteFunnelStepReferences(
        in mutation: inout DashboardKnownWidgetMutation,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws {
        var updatedSteps = mutation.draft.steps
        var stepsChanged = false
        for stepIndex in updatedSteps.indices {
            if rewriteWidgetQueryField, updatedSteps[stepIndex].query == oldName {
                updatedSteps[stepIndex].query = newName
                stepsChanged = true
            }
            guard let stepFormula = updatedSteps[stepIndex].formula, !stepFormula.isEmpty else {
                continue
            }
            let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                in: stepFormula,
                from: oldName,
                to: newName
            )
            if rewritten != stepFormula {
                updatedSteps[stepIndex].formula = rewritten
                stepsChanged = true
            }
        }
        if stepsChanged {
            try mutation.setSteps(updatedSteps)
        }
    }

    internal static func rewriteWidgetQueryAndFormulaReferences(
        _ widget: DashboardWidgetDraft,
        oldName: String,
        newName: String,
        rewriteWidgetQueryField: Bool
    ) throws -> DashboardWidgetDraft {
        var mutation = DashboardKnownWidgetMutation(draft: widget)
        if rewriteWidgetQueryField {
            if widget.query == oldName { mutation.setQuery(newName) }
            if widget.xQuery == oldName { mutation.setXQuery(newName) }
            if widget.yQuery == oldName { mutation.setYQuery(newName) }
            try rewriteWidgetAnnotations(in: &mutation, widget: widget, oldName: oldName, newName: newName)
        }
        if let formulaText = widget.formula, !formulaText.isEmpty {
            let rewritten = try DashboardFormulaTokenRewriter.renameIdentifier(
                in: formulaText, from: oldName, to: newName
            )
            if rewritten != formulaText { mutation.setFormula(rewritten) }
        }
        if !widget.bindings.isEmpty {
            try rewriteDiagramBindingReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        if !widget.columns.isEmpty {
            try rewriteTableColumnReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        if !widget.steps.isEmpty {
            try rewriteFunnelStepReferences(
                in: &mutation,
                oldName: oldName,
                newName: newName,
                rewriteWidgetQueryField: rewriteWidgetQueryField
            )
        }
        return mutation.draft
    }
}
