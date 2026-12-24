// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects how tiles in a `status_grid` widget are ordered.
public enum DashboardStatusGridSort: String, Sendable, Hashable, CaseIterable, Codable {
    case name
    case severity
}

extension DashboardWidget {
    /// Effective tile ordering for `status_grid` widgets, defaulting to `.name` when omitted.
    public var effectiveStatusSort: DashboardStatusGridSort {
        statusSort ?? .name
    }
}
