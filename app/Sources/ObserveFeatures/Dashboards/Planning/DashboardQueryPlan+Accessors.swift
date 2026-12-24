// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlan {
    /// Deduplicated unary (non-streaming) requests in deterministic first-seen order.
    public var unaryRequests: [DashboardRequestKey] {
        requests.filter { !$0.isStream }
    }

    /// Deduplicated live streaming (`log_stream`) requests in deterministic first-seen order.
    public var streamRequests: [DashboardRequestKey] {
        requests.filter(\.isStream)
    }

    /// All widget plans across every section in document order.
    public var allWidgets: [DashboardWidgetPlan] {
        sections.flatMap(\.widgets)
    }

    /// Lookup map of widget plans keyed by positional identity.
    public var widgetsByPosition: [DashboardWidgetPosition: DashboardWidgetPlan] {
        var result: [DashboardWidgetPosition: DashboardWidgetPlan] = [:]
        for section in sections {
            for widget in section.widgets {
                result[widget.position] = widget
            }
        }
        return result
    }

    /// Returns the compiled plan for the widget at `position`, if present.
    public func widgetPlan(at position: DashboardWidgetPosition) -> DashboardWidgetPlan? {
        for section in sections where section.sectionID == position.sectionID {
            return section.widgets.first { $0.position == position }
        }
        return nil
    }
}
