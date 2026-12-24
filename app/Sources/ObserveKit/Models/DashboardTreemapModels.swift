// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects what text is displayed inside leaf tiles of a `treemap` widget.
public enum DashboardTreemapLabels: String, Sendable, Hashable, CaseIterable, Codable {
    case both
    case value
    case percent
    case name
    case none
}

/// Selects how categorical colours are assigned to tiles of a `treemap` widget.
public enum DashboardTreemapColourMode: String, Sendable, Hashable, CaseIterable, Codable {
    case parent
    case leaf
}

extension DashboardWidget {
    /// Effective treemap tile label display mode, defaulting to `.both` when omitted.
    public var effectiveTreemapLabels: DashboardTreemapLabels {
        treemapLabels ?? .both
    }

    /// Effective treemap categorical colouring mode, defaulting to `.parent` when omitted.
    public var effectiveTreemapColour: DashboardTreemapColourMode {
        treemapColour ?? .parent
    }
}
