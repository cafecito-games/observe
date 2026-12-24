// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects the bundled offline geographic boundary catalog and viewport for a `geo_map` widget.
public enum DashboardGeoMapScope: String, Sendable, Hashable, CaseIterable, Codable {
    case world
    case usStates = "us_states"
    case europe
}

extension DashboardWidget {
    /// Effective boundary scope for `geo_map` widgets, defaulting to `.world` when omitted.
    public var effectiveMapScope: DashboardGeoMapScope {
        mapScope ?? .world
    }
}
