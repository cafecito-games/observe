// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Top-level navigation destinations in the Observe iOS app shell.
public enum ObserveTab: String, CaseIterable, Hashable, Codable, Sendable, Identifiable {
    case dashboards
    case issues
    case logs
    case metrics
    case traces

    /// Four exploration destinations grouped under the `EXPLORE` section in regular-width sidebars.
    public static let exploreTabs: [ObserveTab] = [.issues, .logs, .metrics, .traces]

    public var id: String {
        rawValue
    }

    /// Tab bar and sidebar display title matching the Observe mockups.
    public var title: String {
        switch self {
        case .dashboards:
            return "Dashboards"
        case .issues:
            return "Issues"
        case .logs:
            return "Logs"
        case .metrics:
            return "Metrics"
        case .traces:
            return "Traces"
        }
    }

    /// SF Symbol name representing this tab in both compact tab bars and regular sidebars.
    public var systemImage: String {
        switch self {
        case .dashboards:
            return "rectangle.grid.2x2"
        case .issues:
            return "exclamationmark.triangle"
        case .logs:
            return "text.alignleft"
        case .metrics:
            return "chart.xyaxis.line"
        case .traces:
            return "list.bullet.indent"
        }
    }

    /// Concise functional subtitle for placeholder views and accessibility hints.
    public var subtitle: String {
        switch self {
        case .dashboards:
            return "Boards & alerts"
        case .issues:
            return "Unresolved first"
        case .logs:
            return "Live tail"
        case .metrics:
            return "Metric explorer"
        case .traces:
            return "By ID or slowest"
        }
    }
}
