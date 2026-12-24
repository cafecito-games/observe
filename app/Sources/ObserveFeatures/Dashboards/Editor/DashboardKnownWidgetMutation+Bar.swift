// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setOrientation(_ value: DashboardBarOrientation?) {
        guard value != draft.orientation else { return }
        draft.orientation = value
        patchEnum(value, key: "orientation")
    }

    public mutating func setBarMode(_ value: DashboardBarMode?) {
        guard value != draft.barMode else { return }
        draft.barMode = value
        patchEnum(value, key: "bar_mode")
    }

    public mutating func setCategoryBy(_ value: String?) {
        patchOptionalString(value, keyPath: \.categoryBy, key: "category_by")
    }

    public mutating func setSeriesBy(_ value: String?) {
        patchOptionalString(value, keyPath: \.seriesBy, key: "series_by")
    }
}
