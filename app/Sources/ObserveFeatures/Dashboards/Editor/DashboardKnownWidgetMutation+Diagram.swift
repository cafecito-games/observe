// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setMermaid(_ value: String?) {
        let normalized = (value?.isEmpty == true) ? nil : value
        guard normalized != draft.mermaid else { return }
        draft.mermaid = normalized
        if let normalized {
            draft.rawObject["mermaid"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "mermaid")
        }
    }

    public mutating func setBindings(_ value: [DashboardDiagramBindingDraft]) throws {
        var synchronized: [DashboardDiagramBindingDraft] = []
        synchronized.reserveCapacity(value.count)
        var rawElements: [JSONValue] = []
        rawElements.reserveCapacity(value.count)

        for (index, binding) in value.enumerated() {
            let rawBinding = binding.synchronizedRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(rawBinding),
                entity: entity(field: "bindings[\(index)]"),
                path: "bindings[\(index)]"
            )
            var updated = binding
            updated.rawObject = rawBinding
            synchronized.append(updated)
            rawElements.append(.object(rawBinding))
        }

        guard synchronized != draft.bindings else { return }
        draft.bindings = synchronized
        if synchronized.isEmpty {
            draft.rawObject.removeValue(forKey: "bindings")
        } else {
            draft.rawObject["bindings"] = .array(rawElements)
        }
    }
}
