// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setFreshness(_ value: String?) {
        patchOptionalString(value, keyPath: \.freshness, key: "freshness")
    }

    public mutating func setStatusSort(_ value: DashboardStatusGridSort?) {
        guard value != draft.statusSort else { return }
        draft.statusSort = value
        patchEnum(value, key: "status_sort")
    }

    public mutating func setTileValues(_ value: Bool) {
        guard value != draft.tileValues else { return }
        draft.tileValues = value
        if value {
            draft.rawObject["tile_values"] = .bool(true)
        } else {
            draft.rawObject.removeValue(forKey: "tile_values")
        }
    }
}
