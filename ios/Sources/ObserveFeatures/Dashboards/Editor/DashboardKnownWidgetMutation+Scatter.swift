// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setXQuery(_ value: String?) {
        patchOptionalString(value, keyPath: \.xQuery, key: "x_query")
    }

    public mutating func setYQuery(_ value: String?) {
        patchOptionalString(value, keyPath: \.yQuery, key: "y_query")
    }

    public mutating func setXLabel(_ value: String?) {
        patchOptionalString(value, keyPath: \.xLabel, key: "x_label")
    }

    public mutating func setYLabel(_ value: String?) {
        patchOptionalString(value, keyPath: \.yLabel, key: "y_label")
    }

    public mutating func setXUnit(_ value: String?) {
        patchOptionalString(value, keyPath: \.xUnit, key: "x_unit")
    }

    public mutating func setYUnit(_ value: String?) {
        patchOptionalString(value, keyPath: \.yUnit, key: "y_unit")
    }

    public mutating func setMaxPoints(_ value: Int?) throws {
        if let value, !(1...DashboardWidget.maxScatterPoints).contains(value) {
            throw DashboardEditError.invalidFieldValue(
                entity: entity(field: "max_points"),
                reason: "must be between 1 and \(DashboardWidget.maxScatterPoints) (got \(value))."
            )
        }
        guard value != draft.maxPoints else { return }
        draft.maxPoints = value
        if let value {
            draft.rawObject["max_points"] = .integer(Int64(value))
        } else {
            draft.rawObject.removeValue(forKey: "max_points")
        }
    }
}
