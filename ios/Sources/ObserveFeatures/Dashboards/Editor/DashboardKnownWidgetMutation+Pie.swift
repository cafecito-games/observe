// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    public mutating func setPieStyle(_ value: DashboardPieStyle?) {
        guard value != draft.pieStyle else { return }
        draft.pieStyle = value
        patchEnum(value, key: "pie_style")
    }

    public mutating func setShowTotal(_ value: Bool) {
        guard value != draft.showTotal else { return }
        draft.showTotal = value
        if value {
            draft.rawObject["show_total"] = .bool(true)
        } else {
            draft.rawObject.removeValue(forKey: "show_total")
        }
    }

    public mutating func setPieLabels(_ value: DashboardPieLabels?) {
        guard value != draft.pieLabels else { return }
        draft.pieLabels = value
        patchEnum(value, key: "pie_labels")
    }
}
