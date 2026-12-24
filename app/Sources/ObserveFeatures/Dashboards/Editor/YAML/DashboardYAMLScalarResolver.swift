// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Strict YAML 1.2 Core Schema + JSON-safe plain scalar resolver.
internal enum DashboardYAMLScalarResolver: Sendable {
    internal static func isNullLiteral(_ raw: String) -> Bool {
        raw.isEmpty || raw == "~" || raw == "null" || raw == "Null" || raw == "NULL"
    }

    internal static func resolvePlainScalar(
        _ raw: String,
        location: DashboardYAMLLocation?
    ) throws -> JSONValue {
        if isNullLiteral(raw) {
            return .null
        }
        if raw == "true" || raw == "True" || raw == "TRUE" {
            return .bool(true)
        }
        if raw == "false" || raw == "False" || raw == "FALSE" {
            return .bool(false)
        }
        if isNonFiniteFloatLiteral(raw) {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonFiniteNumber,
                    location: location,
                    message: "Non-finite numeric values (NaN or Infinity) are not representable in JSON."
                )
            )
        }
        if isTimestampLiteral(raw) {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .unsupportedScalar,
                    location: location,
                    message:
                        "YAML timestamp scalars are not representable in JSON; quote date/time values as strings."
                )
            )
        }
        if let intValue = try parseIntegerLiteral(raw, location: location) {
            return .integer(intValue)
        }
        if let doubleValue = try parseFloatLiteral(raw, location: location) {
            return .double(doubleValue)
        }
        return .string(raw)
    }

    internal static func isNonFiniteFloatLiteral(_ raw: String) -> Bool {
        switch raw {
        case ".inf", ".Inf", ".INF",
            "+.inf", "+.Inf", "+.INF",
            "-.inf", "-.Inf", "-.INF",
            ".nan", ".NaN", ".NAN":
            return true
        default:
            return false
        }
    }

    internal static func isTimestampLiteral(_ raw: String) -> Bool {
        let bytes = Array(raw.utf8)
        var cursor = 0
        guard consumeISODate(bytes, at: &cursor) else {
            return false
        }
        if cursor == bytes.count {
            return bytes.count == 10
                && isDigit(bytes[5]) && isDigit(bytes[6])
                && isDigit(bytes[8]) && isDigit(bytes[9])
        }
        guard consumeDateTimeSeparator(bytes, at: &cursor),
            consumeTimeOfDay(bytes, at: &cursor)
        else {
            return false
        }
        return consumeOptionalTimezone(bytes, at: &cursor) && cursor == bytes.count
    }

    internal static func matchesCoreFloatSyntax(_ raw: String) -> Bool {
        let bytes = Array(raw.utf8)
        var cursor = 0
        consumeOptionalSign(bytes, at: &cursor)
        guard cursor < bytes.count else {
            return false
        }

        let intDigits = consumeDigits(bytes, at: &cursor)
        if intDigits > 1 && bytes[cursor - intDigits] == UInt8(ascii: "0") {
            return false
        }
        let (hasDot, fracDigits) = consumeFraction(bytes, at: &cursor)
        guard intDigits > 0 || fracDigits > 0 else {
            return false
        }
        let hasExponent = consumeOptionalExponent(bytes, at: &cursor)
        guard hasExponent != nil else {
            return false
        }
        return cursor == bytes.count && (hasDot || hasExponent == true)
    }

    // MARK: - Integer & Float Parsing

    private static func parseIntegerLiteral(
        _ raw: String,
        location: DashboardYAMLLocation?
    ) throws -> Int64? {
        let bytes = Array(raw.utf8)
        guard !bytes.isEmpty else {
            return nil
        }

        var signIndex = 0
        var isNegative = false
        if bytes[0] == UInt8(ascii: "+") {
            signIndex = 1
        } else if bytes[0] == UInt8(ascii: "-") {
            signIndex = 1
            isNegative = true
        }
        guard signIndex < bytes.count else {
            return nil
        }

        let body = bytes[signIndex...]
        if body.count >= 3 && body.first == UInt8(ascii: "0") {
            let prefix = body[body.index(after: body.startIndex)]
            if prefix == UInt8(ascii: "x") || prefix == UInt8(ascii: "o") {
                return try parseRadixInteger(
                    body: body.dropFirst(2),
                    radix: prefix == UInt8(ascii: "x") ? 16 : 8,
                    isNegative: isNegative,
                    location: location
                )
            }
        }

        guard body.allSatisfy(isDigit) else {
            return nil
        }
        if body.count > 1 && body.first == UInt8(ascii: "0") {
            let message =
                "Leading-zero numeric literals are ambiguous in YAML; "
                + "quote as a string or use decimal/0o notation."
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(kind: .unsupportedScalar, location: location, message: message)
            )
        }
        guard let value = Int64(raw) else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .integerOutOfRange,
                    location: location,
                    message: "Integer literal is outside the lossless 64-bit signed integer range."
                )
            )
        }
        return value
    }

    private static func parseRadixInteger(
        body: ArraySlice<UInt8>,
        radix: Int,
        isNegative: Bool,
        location: DashboardYAMLLocation?
    ) throws -> Int64? {
        guard !body.isEmpty else {
            return nil
        }
        let validDigits: Bool
        if radix == 16 {
            validDigits = body.allSatisfy(isHexDigit)
        } else {
            validDigits = body.allSatisfy { $0 >= UInt8(ascii: "0") && $0 <= UInt8(ascii: "7") }
        }
        guard validDigits else {
            return nil
        }
        let digitString = String(bytes: body, encoding: .ascii) ?? ""
        let signedText = isNegative ? "-\(digitString)" : digitString
        guard let value = Int64(signedText, radix: radix) else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .integerOutOfRange,
                    location: location,
                    message: "Integer literal is outside the lossless 64-bit signed integer range."
                )
            )
        }
        return value
    }

    private static func parseFloatLiteral(
        _ raw: String,
        location: DashboardYAMLLocation?
    ) throws -> Double? {
        guard matchesCoreFloatSyntax(raw) else {
            return nil
        }
        guard let value = Double(raw), value.isFinite else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonFiniteNumber,
                    location: location,
                    message: "Floating-point literal overflows to a non-finite number."
                )
            )
        }
        return value
    }
}

extension DashboardYAMLScalarResolver {
    // MARK: - Timestamp & Float Byte Scanners

    private static func consumeISODate(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        guard bytes.count >= 10,
            isDigit(bytes[0]), isDigit(bytes[1]), isDigit(bytes[2]), isDigit(bytes[3]),
            bytes[4] == UInt8(ascii: "-")
        else {
            return false
        }
        cursor = 5
        guard consumeOneOrTwoDigits(bytes, at: &cursor),
            cursor < bytes.count,
            bytes[cursor] == UInt8(ascii: "-")
        else {
            return false
        }
        cursor += 1
        return consumeOneOrTwoDigits(bytes, at: &cursor)
    }

    private static func consumeDateTimeSeparator(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        guard cursor < bytes.count else {
            return false
        }
        let sep = bytes[cursor]
        if sep == UInt8(ascii: "T") || sep == UInt8(ascii: "t") {
            cursor += 1
            return true
        }
        guard sep == UInt8(ascii: " ") || sep == UInt8(ascii: "\t") else {
            return false
        }
        consumeHorizontalSpace(bytes, at: &cursor)
        return true
    }

    private static func consumeTimeOfDay(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        guard consumeOneOrTwoDigits(bytes, at: &cursor),
            cursor < bytes.count, bytes[cursor] == UInt8(ascii: ":")
        else {
            return false
        }
        cursor += 1
        guard consumeTwoDigits(bytes, at: &cursor),
            cursor < bytes.count, bytes[cursor] == UInt8(ascii: ":")
        else {
            return false
        }
        cursor += 1
        guard consumeTwoDigits(bytes, at: &cursor) else {
            return false
        }
        if cursor < bytes.count && bytes[cursor] == UInt8(ascii: ".") {
            cursor += 1
            _ = consumeDigits(bytes, at: &cursor)
        }
        return true
    }

    private static func consumeOptionalTimezone(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        consumeHorizontalSpace(bytes, at: &cursor)
        if cursor == bytes.count {
            return true
        }
        if bytes[cursor] == UInt8(ascii: "Z") {
            cursor += 1
            return true
        }
        guard bytes[cursor] == UInt8(ascii: "+") || bytes[cursor] == UInt8(ascii: "-") else {
            return false
        }
        cursor += 1
        guard consumeOneOrTwoDigits(bytes, at: &cursor) else {
            return false
        }
        if cursor == bytes.count {
            return true
        }
        guard bytes[cursor] == UInt8(ascii: ":") else {
            return false
        }
        cursor += 1
        return consumeTwoDigits(bytes, at: &cursor)
    }

    private static func consumeOptionalSign(_ bytes: [UInt8], at cursor: inout Int) {
        if cursor < bytes.count && (bytes[cursor] == UInt8(ascii: "+") || bytes[cursor] == UInt8(ascii: "-")) {
            cursor += 1
        }
    }

    private static func consumeDigits(_ bytes: [UInt8], at cursor: inout Int) -> Int {
        let start = cursor
        while cursor < bytes.count && isDigit(bytes[cursor]) {
            cursor += 1
        }
        return cursor - start
    }

    private static func consumeFraction(_ bytes: [UInt8], at cursor: inout Int) -> (Bool, Int) {
        guard cursor < bytes.count && bytes[cursor] == UInt8(ascii: ".") else {
            return (false, 0)
        }
        cursor += 1
        return (true, consumeDigits(bytes, at: &cursor))
    }

    /// Returns `true` if a valid exponent was consumed, `false` if no exponent appeared,
    /// or `nil` if an `e`/`E` appeared without digits.
    private static func consumeOptionalExponent(_ bytes: [UInt8], at cursor: inout Int) -> Bool? {
        guard cursor < bytes.count && (bytes[cursor] == UInt8(ascii: "e") || bytes[cursor] == UInt8(ascii: "E")) else {
            return false
        }
        cursor += 1
        consumeOptionalSign(bytes, at: &cursor)
        return consumeDigits(bytes, at: &cursor) > 0 ? true : nil
    }

    private static func consumeHorizontalSpace(_ bytes: [UInt8], at cursor: inout Int) {
        while cursor < bytes.count && (bytes[cursor] == UInt8(ascii: " ") || bytes[cursor] == UInt8(ascii: "\t")) {
            cursor += 1
        }
    }

    private static func isDigit(_ byte: UInt8) -> Bool {
        byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9")
    }

    private static func isHexDigit(_ byte: UInt8) -> Bool {
        isDigit(byte)
            || (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "f"))
            || (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "F"))
    }

    private static func consumeOneOrTwoDigits(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        guard cursor < bytes.count && isDigit(bytes[cursor]) else {
            return false
        }
        cursor += 1
        if cursor < bytes.count && isDigit(bytes[cursor]) {
            cursor += 1
        }
        return true
    }

    private static func consumeTwoDigits(_ bytes: [UInt8], at cursor: inout Int) -> Bool {
        guard cursor + 1 < bytes.count, isDigit(bytes[cursor]), isDigit(bytes[cursor + 1]) else {
            return false
        }
        cursor += 2
        return true
    }
}
