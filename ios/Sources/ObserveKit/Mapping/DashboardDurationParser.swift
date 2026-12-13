// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Strict parser for positive Go `time.ParseDuration` strings used by dashboard
/// `range`, `refresh`, `step`, `compare`, and `compare_offset` fields.
public enum DashboardDurationParser: Sendable {
    private static let tenSecondsNanoseconds: Int64 = 10 * 1_000_000_000

    /// Parses a strictly positive, finite Go duration string into exact nanoseconds.
    ///
    /// Accepts compound forms such as `"1h30m"`, `"500ms"`, `"1.5m"`, `"10s"`, `"24h"`, and `"168h"`.
    /// Rejects zero, negative values, whitespace, unknown units (such as `"d"` or `"w"`), and overflow.
    public static func parsePositiveDurationNanoseconds(_ raw: String) -> Int64? {
        TimeRange.parsePositiveGoDurationNanoseconds(raw)
    }

    /// Parses a strictly positive, finite Go duration string into seconds.
    ///
    /// Accepts compound forms such as `"1h30m"`, `"500ms"`, `"1.5m"`, and `"10s"`.
    /// Rejects zero, negative values, whitespace, unknown units (such as `"d"`), and overflow.
    public static func parsePositiveDuration(_ raw: String) -> TimeInterval? {
        TimeRange.parsePositiveGoDuration(raw)
    }

    /// Reports whether `raw` is a positive Go duration exactly divisible by `10s`.
    public static func isDivisibleByTenSeconds(_ raw: String) -> Bool {
        guard let totalNanoseconds = parsePositiveDurationNanoseconds(raw) else {
            return false
        }
        return totalNanoseconds >= tenSecondsNanoseconds && totalNanoseconds % tenSecondsNanoseconds == 0
    }
}
