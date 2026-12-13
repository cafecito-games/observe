// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setTreemapLabels(_ value: DashboardTreemapLabels?) {
        guard value != draft.treemapLabels else { return }
        draft.treemapLabels = value
        patchEnum(value, key: "treemap_labels")
    }

    public mutating func setTreemapColour(_ value: DashboardTreemapColourMode?) {
        guard value != draft.treemapColour else { return }
        draft.treemapColour = value
        patchEnum(value, key: "treemap_colour")
    }
}
