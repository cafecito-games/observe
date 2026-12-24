// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setHeatmapMode(_ value: DashboardHeatmapMode?) {
        guard value != draft.heatmapMode else { return }
        draft.heatmapMode = value
        patchEnum(value, key: "heatmap_mode")
    }
}
