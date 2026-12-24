// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects how a `histogram` widget renders distribution buckets.
public enum DashboardHistogramMode: String, Sendable, Hashable, CaseIterable, Codable {
    case bars
    case cdf
}

extension DashboardWidget {
    /// Effective histogram display mode, defaulting to `.bars` when omitted.
    public var effectiveHistogramMode: DashboardHistogramMode {
        histogramMode ?? .bars
    }
}
