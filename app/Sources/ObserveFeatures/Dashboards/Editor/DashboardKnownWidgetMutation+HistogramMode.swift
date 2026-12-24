// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setHistogramMode(_ value: DashboardHistogramMode?) {
        guard value != draft.histogramMode else { return }
        draft.histogramMode = value
        patchEnum(value, key: "histogram_mode")
    }
}
