// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    /// Sets `state_map` entries on a `state_timeline` widget while validating finite numeric fields
    /// and preserving unrecognized sibling keys on every entry.
    public mutating func setStateMap(_ value: [DashboardStateMappingDraft]) throws {
        var compiledEntries: [DashboardStateMappingDraft] = []
        compiledEntries.reserveCapacity(value.count)

        for (index, entry) in value.enumerated() {
            let prefix = "state_map[\(index)]"
            if let exact = entry.value {
                _ = try DashboardEditValidation.requireFiniteDouble(
                    exact,
                    entity: entity(field: "\(prefix).value"),
                    path: "\(prefix).value"
                )
            }
            if let minBound = entry.min {
                _ = try DashboardEditValidation.requireFiniteDouble(
                    minBound,
                    entity: entity(field: "\(prefix).min"),
                    path: "\(prefix).min"
                )
            }
            if let maxBound = entry.max {
                _ = try DashboardEditValidation.requireFiniteDouble(
                    maxBound,
                    entity: entity(field: "\(prefix).max"),
                    path: "\(prefix).max"
                )
            }
            let rawObject = entry.compiledRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(rawObject),
                entity: entity(field: prefix),
                path: prefix
            )
            compiledEntries.append(
                DashboardStateMappingDraft(
                    label: entry.label,
                    tone: entry.tone,
                    value: entry.value,
                    min: entry.min,
                    max: entry.max,
                    rawObject: rawObject
                )
            )
        }

        guard compiledEntries != draft.stateMap else { return }
        draft.stateMap = compiledEntries
        if compiledEntries.isEmpty {
            draft.rawObject.removeValue(forKey: "state_map")
        } else {
            draft.rawObject["state_map"] = .array(compiledEntries.map { .object($0.rawObject) })
        }
    }
}
