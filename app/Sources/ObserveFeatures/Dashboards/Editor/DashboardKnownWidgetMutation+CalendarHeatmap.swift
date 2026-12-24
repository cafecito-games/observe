// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setTimeZone(_ value: String?) {
        patchOptionalString(value, keyPath: \.timeZone, key: "time_zone")
    }

    public mutating func setWeekStart(_ value: DashboardWeekStart?) {
        guard value != draft.weekStart else { return }
        draft.weekStart = value
        patchEnum(value, key: "week_start")
    }

    public mutating func setColourScale(_ value: DashboardColourScale?) {
        guard value != draft.colourScale else { return }
        draft.colourScale = value
        patchEnum(value, key: "colour_scale")
    }
}
