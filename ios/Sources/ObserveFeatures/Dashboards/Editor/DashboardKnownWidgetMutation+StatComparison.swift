// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setCompareOffset(_ value: String?) {
        patchOptionalString(value, keyPath: \.compareOffset, key: "compare_offset")
    }

    public mutating func setCompareDisplay(_ value: DashboardCompareDisplay?) {
        guard value != draft.compareDisplay else { return }
        draft.compareDisplay = value
        patchEnum(value, key: "compare_display")
    }

    public mutating func setTrendPolarity(_ value: DashboardTrendPolarity?) {
        guard value != draft.trendPolarity else { return }
        draft.trendPolarity = value
        patchEnum(value, key: "trend_polarity")
    }

    public mutating func setTarget(_ value: Double?) throws {
        if let value {
            _ = try DashboardEditValidation.requireFiniteDouble(
                value,
                entity: entity(field: "target"),
                path: "target"
            )
            guard value > 0 else {
                throw DashboardEditError.invalidFieldValue(
                    entity: entity(field: "target"),
                    reason: "must be a positive finite number."
                )
            }
        }
        guard value != draft.target else { return }
        draft.target = value
        if let value {
            draft.rawObject["target"] = .double(value)
        } else {
            draft.rawObject.removeValue(forKey: "target")
        }
    }

    /// Atomically updates stat comparison mode so mutually exclusive `compare` and `compare_offset`
    /// fields never enter a partial conflicting state, clearing dependent comparison display options
    /// when disabling comparison altogether.
    public mutating func setComparisonConfiguration(
        compare: DashboardCompareMode?,
        compareOffset: String?,
        clearDependentOptionsWhenInactive: Bool = true
    ) {
        setCompare(compare)
        setCompareOffset(compareOffset)
        if clearDependentOptionsWhenInactive && draft.compare == nil && draft.compareOffset == nil {
            setCompareDisplay(nil)
            setTrendPolarity(nil)
        }
    }
}
