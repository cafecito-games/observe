// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal enum DashboardFormulaTokenKind: Sendable, Equatable {
    case endOfInput
    case number
    case identifier
    case plus
    case minus
    case star
    case slash
    case leftParen
    case rightParen
    case comma
}

internal struct DashboardFormulaToken: Sendable, Equatable {
    internal let kind: DashboardFormulaTokenKind
    internal let text: String
    internal let position: Int
    internal let length: Int
}

internal enum DashboardFormulaLexer {
    private static let confusableScalars: [Unicode.Scalar: String] = [
        "\u{2010}": "hyphen '\u{2010}' is not an operator (use '-')",
        "\u{2011}": "non-breaking hyphen '\u{2011}' is not an operator (use '-')",
        "\u{2012}": "figure dash '\u{2012}' is not an operator (use '-')",
        "\u{2013}": "en dash '\u{2013}' is not an operator (use '-')",
        "\u{2014}": "em dash '\u{2014}' is not an operator (use '-')",
        "\u{2015}": "horizontal bar '\u{2015}' is not an operator (use '-')",
        "\u{2212}": "minus sign '\u{2212}' is not an operator (use '-')",
        "\u{00D7}": "multiplication sign '\u{00D7}' is not an operator (use '*')",
        "\u{00F7}": "division sign '\u{00F7}' is not an operator (use '/')",
        "\u{2044}": "fraction slash '\u{2044}' is not an operator (use '/')",
        "\u{00A0}": "non-breaking space is not valid whitespace (use a plain space)",
        "\u{2007}": "figure space is not valid whitespace (use a plain space)",
        "\u{202F}": "narrow no-break space is not valid whitespace (use a plain space)",
        "\u{3000}": "ideographic space is not valid whitespace (use a plain space)",
        "\u{2018}": "curly quote '\u{2018}' is not valid in a formula",
        "\u{2019}": "curly quote '\u{2019}' is not valid in a formula",
        "\u{201C}": "curly quote '\u{201C}' is not valid in a formula",
        "\u{201D}": "curly quote '\u{201D}' is not valid in a formula",
        "\u{FF08}": "fullwidth parenthesis '\u{FF08}' is not valid in a formula (use '(')",
        "\u{FF09}": "fullwidth parenthesis '\u{FF09}' is not valid in a formula (use ')')",
    ]

    internal static func tokenize(_ input: String) throws -> [DashboardFormulaToken] {
        let bytes = Array(input.utf8)
        var tokens: [DashboardFormulaToken] = []
        var index = 0

        while index < bytes.count {
            let byte = bytes[index]
            if isASCIIWhitespace(byte) {
                index += 1
                continue
            }
            if let singleCharToken = singleCharacterToken(for: byte, position: index) {
                tokens.append(singleCharToken)
                index += 1
                continue
            }
            if isNumberStart(in: bytes, at: index) {
                tokens.append(try scanNumber(in: bytes, from: &index))
                continue
            }
            if DashboardFormulaReservedNames.isIdentifierStart(byte) {
                tokens.append(scanIdentifier(in: bytes, from: &index))
                continue
            }
            throw unexpectedCharacterDiagnostic(in: input, byteIndex: index)
        }

        tokens.append(
            DashboardFormulaToken(
                kind: .endOfInput,
                text: "",
                position: input.unicodeScalars.count,
                length: 0
            )
        )
        return tokens
    }

    private static func isNumberStart(in bytes: [UInt8], at index: Int) -> Bool {
        let byte = bytes[index]
        if isASCIIDigit(byte) {
            return true
        }
        return byte == UInt8(ascii: ".") && index + 1 < bytes.count && isASCIIDigit(bytes[index + 1])
    }

    private static func scanIdentifier(in bytes: [UInt8], from index: inout Int) -> DashboardFormulaToken {
        let start = index
        index += 1
        while index < bytes.count, DashboardFormulaReservedNames.isIdentifierContinue(bytes[index]) {
            index += 1
        }
        let text = utf8Slice(bytes, start: start, end: index)
        return DashboardFormulaToken(kind: .identifier, text: text, position: start, length: index - start)
    }

    private static func singleCharacterToken(for byte: UInt8, position: Int) -> DashboardFormulaToken? {
        let kindAndText: (DashboardFormulaTokenKind, String)?
        switch byte {
        case UInt8(ascii: "+"): kindAndText = (.plus, "+")
        case UInt8(ascii: "-"): kindAndText = (.minus, "-")
        case UInt8(ascii: "*"): kindAndText = (.star, "*")
        case UInt8(ascii: "/"): kindAndText = (.slash, "/")
        case UInt8(ascii: "("): kindAndText = (.leftParen, "(")
        case UInt8(ascii: ")"): kindAndText = (.rightParen, ")")
        case UInt8(ascii: ","): kindAndText = (.comma, ",")
        default: kindAndText = nil
        }

        guard let (kind, text) = kindAndText else {
            return nil
        }
        return DashboardFormulaToken(kind: kind, text: text, position: position, length: 1)
    }

    private static func scanNumber(in bytes: [UInt8], from index: inout Int) throws -> DashboardFormulaToken {
        let start = index
        try scanMantissa(in: bytes, start: start, index: &index)
        try scanOptionalExponent(in: bytes, start: start, index: &index)

        if index < bytes.count {
            let nextByte = bytes[index]
            if nextByte == UInt8(ascii: ".") || DashboardFormulaReservedNames.isIdentifierStart(nextByte) {
                let end = numericLiteralEnd(in: bytes, from: index)
                let badText = utf8Slice(bytes, start: start, end: end)
                throw DashboardFormulaDiagnostic(
                    kind: .malformedNumber,
                    message: "malformed numeric literal \"\(badText)\"",
                    span: DashboardFormulaSpan(runeOffset: start, runeLength: end - start)
                )
            }
        }

        let text = utf8Slice(bytes, start: start, end: index)
        return DashboardFormulaToken(kind: .number, text: text, position: start, length: index - start)
    }

    private static func scanMantissa(in bytes: [UInt8], start: Int, index: inout Int) throws {
        if bytes[index] == UInt8(ascii: ".") {
            index += 1
            consumeDigits(in: bytes, index: &index)
            return
        }
        consumeDigits(in: bytes, index: &index)
        guard index < bytes.count, bytes[index] == UInt8(ascii: ".") else {
            return
        }
        index += 1
        guard index < bytes.count, isASCIIDigit(bytes[index]) else {
            let badText = utf8Slice(bytes, start: start, end: index)
            throw DashboardFormulaDiagnostic(
                kind: .malformedNumber,
                message: "malformed decimal literal \"\(badText)\"",
                span: DashboardFormulaSpan(runeOffset: start, runeLength: index - start)
            )
        }
        consumeDigits(in: bytes, index: &index)
    }

    private static func scanOptionalExponent(in bytes: [UInt8], start: Int, index: inout Int) throws {
        guard index < bytes.count, bytes[index] == UInt8(ascii: "e") || bytes[index] == UInt8(ascii: "E") else {
            return
        }
        index += 1
        if index < bytes.count, bytes[index] == UInt8(ascii: "+") || bytes[index] == UInt8(ascii: "-") {
            index += 1
        }
        guard index < bytes.count, isASCIIDigit(bytes[index]) else {
            let end = numericLiteralEnd(in: bytes, from: index)
            let badText = utf8Slice(bytes, start: start, end: end)
            throw DashboardFormulaDiagnostic(
                kind: .malformedNumber,
                message: "malformed numeric literal \"\(badText)\"",
                span: DashboardFormulaSpan(runeOffset: start, runeLength: end - start)
            )
        }
        consumeDigits(in: bytes, index: &index)
    }

    private static func consumeDigits(in bytes: [UInt8], index: inout Int) {
        while index < bytes.count, isASCIIDigit(bytes[index]) {
            index += 1
        }
    }

    private static func numericLiteralEnd(in bytes: [UInt8], from index: Int) -> Int {
        var end = index
        while end < bytes.count && isMalformedLiteralContinuation(bytes[end]) {
            end += 1
        }
        return end
    }

    private static func isMalformedLiteralContinuation(_ byte: UInt8) -> Bool {
        byte == UInt8(ascii: ".")
            || byte == UInt8(ascii: "+")
            || byte == UInt8(ascii: "-")
            || DashboardFormulaReservedNames.isIdentifierContinue(byte)
    }

    private static func utf8Slice(_ bytes: [UInt8], start: Int, end: Int) -> String {
        String(bytes: bytes[start..<end], encoding: .utf8) ?? ""
    }

    private static func unexpectedCharacterDiagnostic(
        in input: String,
        byteIndex: Int
    ) -> DashboardFormulaDiagnostic {
        let utf8View = input.utf8
        let targetUTF8Index = utf8View.index(utf8View.startIndex, offsetBy: byteIndex)
        let runeIndex = input[..<targetUTF8Index].unicodeScalars.count
        let span = DashboardFormulaSpan(runeOffset: runeIndex, runeLength: 1)

        guard targetUTF8Index < utf8View.endIndex,
            let scalarIndex = String.UnicodeScalarView.Index(targetUTF8Index, within: input.unicodeScalars)
        else {
            return DashboardFormulaDiagnostic(kind: .unexpectedCharacter, message: "unexpected character", span: span)
        }

        let scalar = input.unicodeScalars[scalarIndex]
        if let confusableMessage = confusableScalars[scalar] {
            return DashboardFormulaDiagnostic(kind: .confusableCharacter, message: confusableMessage, span: span)
        }
        return DashboardFormulaDiagnostic(
            kind: .unexpectedCharacter,
            message: "unexpected character '\(scalar)'",
            span: span
        )
    }

    private static func isASCIIWhitespace(_ byte: UInt8) -> Bool {
        byte == UInt8(ascii: " ")
            || byte == UInt8(ascii: "\t")
            || byte == UInt8(ascii: "\n")
            || byte == UInt8(ascii: "\r")
    }

    private static func isASCIIDigit(_ byte: UInt8) -> Bool {
        byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9")
    }
}
