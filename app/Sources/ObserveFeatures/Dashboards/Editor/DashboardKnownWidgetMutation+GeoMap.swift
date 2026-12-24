// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setMapScope(_ value: DashboardGeoMapScope?) {
        guard value != draft.mapScope else { return }
        draft.mapScope = value
        patchEnum(value, key: "map_scope")
    }

    public mutating func setRegionDimension(_ value: String?) {
        patchOptionalString(value, keyPath: \.regionDimension, key: "region_dimension")
    }
}
