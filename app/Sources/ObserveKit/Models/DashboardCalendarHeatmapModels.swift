// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// First day of each week column in a `calendar_heatmap` widget.
public enum DashboardWeekStart: String, Sendable, Hashable, CaseIterable, Codable {
    case monday
    case sunday
}

/// Perceptually ordered luminance colour scale for `calendar_heatmap` widgets.
public enum DashboardColourScale: String, Sendable, Hashable, CaseIterable, Codable {
    case sequential
    case severity
}

extension DashboardWidget {
    /// Default IANA time zone used when a `calendar_heatmap` widget omits `time_zone`.
    public static let defaultCalendarHeatmapTimeZone = "UTC"

    /// Effective `calendar_heatmap` time zone, defaulting to `"UTC"` when omitted.
    public var effectiveTimeZone: String {
        guard let timeZone, !timeZone.isEmpty else {
            return Self.defaultCalendarHeatmapTimeZone
        }
        return timeZone
    }

    /// Effective `calendar_heatmap` week start, defaulting to `.monday` when omitted.
    public var effectiveWeekStart: DashboardWeekStart {
        weekStart ?? .monday
    }

    /// Effective `calendar_heatmap` colour scale, defaulting to `.sequential` when omitted.
    public var effectiveColourScale: DashboardColourScale {
        colourScale ?? .sequential
    }
}
