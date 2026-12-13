// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects how a `stat` widget formats its comparison delta.
public enum DashboardCompareDisplay: String, Sendable, Hashable, CaseIterable, Codable {
    case both
    case absolute
    case relative
}

/// Declares whether an increase or decrease in a `stat` comparison is favorable.
public enum DashboardTrendPolarity: String, Sendable, Hashable, CaseIterable, Codable {
    case higherIsBetter = "higher_is_better"
    case lowerIsBetter = "lower_is_better"
}

extension DashboardWidget {
    /// Effective comparison delta display mode, defaulting to `.both` when omitted.
    public var effectiveCompareDisplay: DashboardCompareDisplay {
        compareDisplay ?? .both
    }
}
