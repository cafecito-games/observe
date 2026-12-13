// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Bar axis orientation for `bar` widgets (`.horizontal` by default, or `.vertical`).
public enum DashboardBarOrientation: String, Sendable, Hashable, CaseIterable, Codable {
    case horizontal
    case vertical
}

/// Layout mode for `bar` widgets (`.ranked` by default, or multi-series `.grouped`, `.stacked`, `.stackedPercent`).
public enum DashboardBarMode: String, Sendable, Hashable, CaseIterable, Codable {
    case ranked
    case grouped
    case stacked
    case stackedPercent = "stacked_percent"

    /// Whether this mode compares multiple series across each category.
    public var isMultiSeries: Bool {
        switch self {
        case .ranked:
            return false
        case .grouped, .stacked, .stackedPercent:
            return true
        }
    }

    /// Whether this mode stacks series values additively per category.
    public var isStacked: Bool {
        switch self {
        case .ranked, .grouped:
            return false
        case .stacked, .stackedPercent:
            return true
        }
    }
}
