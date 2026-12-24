// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Reserved formula names and identifier rules synchronized with `sdk/go/dashboard/formula/reserved.go`.
public enum DashboardFormulaReservedNames: Sendable {
    /// Sorted list of identifiers reserved for future formula functions or keywords.
    public static let allNames: [String] = [
        "abs",
        "and",
        "avg",
        "ceil",
        "clamp",
        "coalesce",
        "count",
        "delta",
        "deriv",
        "exp",
        "false",
        "floor",
        "if",
        "increase",
        "irate",
        "last",
        "ln",
        "log",
        "log10",
        "log2",
        "max",
        "min",
        "not",
        "null",
        "offset",
        "or",
        "pow",
        "quantile",
        "rate",
        "round",
        "sqrt",
        "sum",
        "time_shift",
        "true",
    ]

    private static let reservedSet: Set<String> = Set(allNames)

    /// Reports whether `name` is reserved (case-insensitively) and cannot be used as a query or formula name.
    public static func isReserved(_ name: String) -> Bool {
        reservedSet.contains(name.lowercased())
    }

    /// Reports whether `name` matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`.
    public static func isValidIdentifier(_ name: String) -> Bool {
        let bytes = Array(name.utf8)
        guard !bytes.isEmpty, bytes.count <= 64 else {
            return false
        }
        guard isIdentifierStart(bytes[0]) else {
            return false
        }
        for byte in bytes.dropFirst() where !isIdentifierContinue(byte) {
            return false
        }
        return true
    }

    internal static func isIdentifierStart(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "Z"))
            || byte == UInt8(ascii: "_")
    }

    internal static func isIdentifierContinue(_ byte: UInt8) -> Bool {
        isIdentifierStart(byte) || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }
}
