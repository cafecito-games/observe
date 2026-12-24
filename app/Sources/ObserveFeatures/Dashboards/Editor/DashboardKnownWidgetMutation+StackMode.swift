// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setStackMode(_ value: DashboardStackMode?) {
        guard value != draft.stackMode else { return }
        draft.stackMode = value
        patchEnum(value, key: "stack_mode")
    }
}
