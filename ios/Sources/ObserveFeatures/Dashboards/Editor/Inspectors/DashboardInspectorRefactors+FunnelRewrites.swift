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
}
