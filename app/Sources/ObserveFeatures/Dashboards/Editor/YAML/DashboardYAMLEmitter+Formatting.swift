// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardYAMLEmitter {
    internal static func sortedKeys(
        of object: [String: JSONValue],
        context: MappingContext
    ) -> [String] {
        let preferred = context.preferredKeyOrder
        guard !preferred.isEmpty else {
            return object.keys.sorted()
        }
        var rankByKey: [String: Int] = [:]
        rankByKey.reserveCapacity(preferred.count)
        for (rank, key) in preferred.enumerated() {
            rankByKey[key] = rank
        }
        return object.keys.sorted { lhs, rhs in
            switch (rankByKey[lhs], rankByKey[rhs]) {
            case (let lhsRank?, let rhsRank?):
                return lhsRank < rhsRank
            case (.some, .none):
                return true
            case (.none, .some):
                return false
            case (.none, .none):
                return lhs < rhs
            }
        }
    }

    internal static func formatInlineScalar(_ value: JSONValue) throws -> String {
        switch value {
        case .null:
            return "null"
        case .bool(let flag):
            return flag ? "true" : "false"
        case .integer(let number):
            return String(number)
        case .double(let number):
            guard number.isFinite else {
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .nonFiniteNumber,
                        message: "Cannot project non-finite numeric value to YAML."
                    )
                )
            }
            if number == 0 {
                return "0"
            }
            if number.rounded() == number, abs(number) < 1e15, let exactInt = Int64(exactly: number) {
                return String(exactInt)
            }
            return String(number)
        case .string(let text):
            return formatSingleLineString(text)
        case .array, .object:
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .projectionFailed,
                    message: "Unexpected container value while formatting inline YAML scalar."
                )
            )
        }
    }

    internal static func formatKey(_ key: String) -> String {
        needsQuoting(key, isKey: true) ? doubleQuote(key) : key
    }

    internal static func formatSingleLineString(_ text: String) -> String {
        needsQuoting(text, isKey: false) ? doubleQuote(text) : text
    }

    internal static func canEmitAsLiteralBlockScalar(_ text: String) -> Bool {
        guard text.contains("\n") else {
            return false
        }
        for scalar in text.unicodeScalars where scalar != "\n" {
            if scalar == "\r" || scalar == "\t" || isControlOrLineSeparator(scalar) {
                return false
            }
        }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        guard let firstNonEmpty = lines.first(where: { !$0.isEmpty }) else {
            return false
        }
        return firstNonEmpty.first != " "
    }

    internal static func trailingNewlineCount(in text: String) -> Int {
        var count = 0
        for scalar in text.unicodeScalars.reversed() {
            if scalar == "\n" {
                count += 1
            } else {
                break
            }
        }
        return count
    }

    private static func needsQuoting(_ text: String, isKey: Bool) -> Bool {
        if text.isEmpty || (isKey && text.count > 128) {
            return true
        }
        guard let first = text.unicodeScalars.first, let last = text.unicodeScalars.last else {
            return true
        }
        if first == " " || first == "\t" || last == " " || last == "\t" {
            return true
        }
        if hasLeadingSyntaxIndicator(first, fullText: text) {
            return true
        }
        if isAmbiguousScalarKeywordOrLiteral(text) {
            return true
        }
        return containsUnsafeCharacterOrSequence(text)
    }

    private static func hasLeadingSyntaxIndicator(_ first: UnicodeScalar, fullText: String) -> Bool {
        switch first {
        case "-", "?", ":", ",", "[", "]", "{", "}", "#", "&", "*", "!", "|", ">", "'", "\"", "%", "@", "`":
            return true
        default:
            return fullText.hasPrefix("---") || fullText.hasPrefix("...")
        }
    }

    private static func isAmbiguousScalarKeywordOrLiteral(_ text: String) -> Bool {
        switch text.lowercased() {
        case "null", "~", "true", "false", "yes", "no", "on", "off", "y", "n",
            ".inf", "+.inf", "-.inf", ".nan", "<<", "=":
            return true
        default:
            break
        }
        if looksNumericOrSexagesimal(text) {
            return true
        }
        return DashboardYAMLScalarResolver.isTimestampLiteral(text)
    }

    private static func looksNumericOrSexagesimal(_ text: String) -> Bool {
        if DashboardYAMLScalarResolver.matchesCoreFloatSyntax(text) {
            return true
        }
        let bytes = Array(text.utf8)
        var cursor = 0
        if bytes[cursor] == UInt8(ascii: "+") || bytes[cursor] == UInt8(ascii: "-") {
            cursor += 1
        }
        guard cursor < bytes.count else {
            return false
        }
        let body = bytes[cursor...]
        if isNumericWithUnderscores(body) || hasRadixPrefix(body) {
            return true
        }
        return isSexagesimalCandidate(text: text, body: body)
    }

    private static func isNumericWithUnderscores(_ body: ArraySlice<UInt8>) -> Bool {
        let allDigitOrUnderscore = body.allSatisfy { byte in
            (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9")) || byte == UInt8(ascii: "_")
        }
        guard allDigitOrUnderscore else {
            return false
        }
        return body.contains { $0 >= UInt8(ascii: "0") && $0 <= UInt8(ascii: "9") }
    }

    private static func hasRadixPrefix(_ body: ArraySlice<UInt8>) -> Bool {
        guard body.count >= 2, body.first == UInt8(ascii: "0") else {
            return false
        }
        let second = body[body.index(after: body.startIndex)]
        switch second {
        case UInt8(ascii: "x"), UInt8(ascii: "X"),
            UInt8(ascii: "o"), UInt8(ascii: "O"),
            UInt8(ascii: "b"), UInt8(ascii: "B"):
            return true
        default:
            return false
        }
    }

    private static func isSexagesimalCandidate(text: String, body: ArraySlice<UInt8>) -> Bool {
        guard text.contains(":") else {
            return false
        }
        return body.allSatisfy { byte in
            (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
                || byte == UInt8(ascii: ":")
                || byte == UInt8(ascii: ".")
        }
    }

    private static func containsUnsafeCharacterOrSequence(_ text: String) -> Bool {
        let scalars = Array(text.unicodeScalars)
        for (index, scalar) in scalars.enumerated() {
            if isControlOrLineSeparator(scalar) {
                return true
            }
            switch scalar {
            case ",", "[", "]", "{", "}", "'", "\"", "\\":
                return true
            case ":":
                if index + 1 == scalars.count {
                    return true
                }
                let next = scalars[index + 1]
                if next == " " || next == "\t" {
                    return true
                }
            case "#":
                if index == 0 || scalars[index - 1] == " " || scalars[index - 1] == "\t" {
                    return true
                }
            default:
                continue
            }
        }
        return false
    }

    private static func isControlOrLineSeparator(_ scalar: UnicodeScalar) -> Bool {
        let value = scalar.value
        if value < 0x20 || value == 0x7F {
            return true
        }
        if value >= 0x80 && value <= 0x9F {
            return true
        }
        return value == 0x0085 || value == 0x2028 || value == 0x2029
    }

    private static func doubleQuote(_ text: String) -> String {
        var quoted = "\""
        quoted.reserveCapacity(text.count + 2)
        for scalar in text.unicodeScalars {
            switch scalar {
            case "\"":
                quoted.append("\\\"")
            case "\\":
                quoted.append("\\\\")
            case "\0":
                quoted.append("\\0")
            case "\t":
                quoted.append("\\t")
            case "\n":
                quoted.append("\\n")
            case "\r":
                quoted.append("\\r")
            default:
                if isControlOrLineSeparator(scalar) {
                    let format = scalar.value <= 0xFFFF ? "\\u%04X" : "\\U%08X"
                    quoted.append(String(format: format, scalar.value))
                } else {
                    quoted.unicodeScalars.append(scalar)
                }
            }
        }
        quoted.append("\"")
        return quoted
    }
}
