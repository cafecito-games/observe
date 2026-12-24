// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    /// Sets ordered conversion `steps` on a `funnel` widget while validating finite numeric
    /// unknown fields and preserving unrecognized sibling keys on every stage.
    public mutating func setSteps(_ value: [DashboardFunnelStepDraft]) throws {
        var compiledSteps: [DashboardFunnelStepDraft] = []
        compiledSteps.reserveCapacity(value.count)

        for (index, step) in value.enumerated() {
            let prefix = "steps[\(index)]"
            let rawObject = step.compiledRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(rawObject),
                entity: entity(field: prefix),
                path: prefix
            )
            compiledSteps.append(
                DashboardFunnelStepDraft(
                    id: step.id,
                    stepID: DashboardEditValidation.normalizeOptionalString(step.stepID),
                    label: step.label,
                    query: DashboardEditValidation.normalizeOptionalString(step.query),
                    formula: step.formula,
                    aggregation: step.aggregation,
                    rawObject: rawObject
                )
            )
        }

        guard compiledSteps != draft.steps else { return }
        draft.steps = compiledSteps
        if compiledSteps.isEmpty {
            draft.rawObject.removeValue(forKey: "steps")
        } else {
            draft.rawObject["steps"] = .array(compiledSteps.map { .object($0.rawObject) })
        }
    }

    /// Sets `funnel_layout` on a `funnel` widget (or removes it when `nil`).
    public mutating func setFunnelLayout(_ value: DashboardFunnelLayout?) {
        guard draft.funnelLayout != value else { return }
        draft.funnelLayout = value
        if let value {
            draft.rawObject["funnel_layout"] = .string(value.rawValue)
        } else {
            draft.rawObject.removeValue(forKey: "funnel_layout")
        }
    }
}
