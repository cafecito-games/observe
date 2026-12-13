// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Strict IANA time zone validator and resolver with wire parity to `sdk/go/dashboard.IsValidTimeZone`.
///
/// Accepts `"UTC"` (resolved to `TimeZone(secondsFromGMT: 0)!`) or a valid slash-qualified IANA
/// `Area/Location` or `Area/Region/Location` identifier whose segments match `^[A-Za-z][A-Za-z0-9_+-]*$`
/// with uppercase initial characters and resolve via `TimeZone(identifier:)`. Rejects `"Local"`,
/// whitespace-padded strings, 3-letter abbreviations (`EST`, `PST`), numeric offsets (`+05:30`,
/// `GMT+5`, `UTC+5`), path traversal, and unknown identifiers.
public enum DashboardTimeZoneResolver: Sendable {
    public static let defaultIdentifier = "UTC"

    /// Reports whether `identifier` is accepted by Observe's dashboard `time_zone` contract.
    public static func isValid(_ identifier: String) -> Bool {
        resolve(identifier) != nil
    }

    /// Resolves `identifier` to a Foundation ``TimeZone`` or returns `nil` when invalid.
    public static func resolve(_ identifier: String) -> TimeZone? {
        if identifier == defaultIdentifier {
            return TimeZone(secondsFromGMT: 0)
        }
        let segments = identifier.split(separator: "/", omittingEmptySubsequences: false)
        guard segments.count == 2 || segments.count == 3 else {
            return nil
        }
        for segment in segments {
            guard isValidSegment(segment) else {
                return nil
            }
        }
        return TimeZone(identifier: identifier)
    }

    private static func isValidSegment(_ segment: Substring) -> Bool {
        guard let firstScalar = segment.unicodeScalars.first else {
            return false
        }
        guard firstScalar.value >= 65 && firstScalar.value <= 90 else {
            return false
        }
        for scalar in segment.unicodeScalars.dropFirst() {
            let value = scalar.value
            let isUpper = value >= 65 && value <= 90
            let isLower = value >= 97 && value <= 122
            let isDigit = value >= 48 && value <= 57
            let isAllowedPunctuation = value == 95 || value == 43 || value == 45  // '_', '+', '-'
            guard isUpper || isLower || isDigit || isAllowedPunctuation else {
                return false
            }
        }
        return true
    }
}
