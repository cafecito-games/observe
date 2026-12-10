// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Arithmetic operator supported by the Observe dashboard formula grammar.
public enum DashboardFormulaOperator: String, Sendable, Hashable, CaseIterable, Codable {
    case add = "+"
    case subtract = "-"
    case multiply = "*"
    case divide = "/"
}

/// Source range expressed as 0-based Unicode scalar (Go rune) offsets into a formula string.
public struct DashboardFormulaSpan: Sendable, Hashable, Codable {
    /// Zero-based Unicode scalar offset from the start of the expression text.
    public let runeOffset: Int
    /// Number of Unicode scalars covered by the span.
    public let runeLength: Int

    public init(runeOffset: Int, runeLength: Int) {
        self.runeOffset = runeOffset
        self.runeLength = runeLength
    }

    /// Safely converts this Unicode-scalar span into a `Character`-aligned `Range<String.Index>`
    /// suitable for underlining composed Unicode text without trapping on grapheme boundaries.
    public func stringRange(in text: String) -> Range<String.Index>? {
        guard runeOffset >= 0, runeLength >= 0 else {
            return nil
        }
        let scalars = text.unicodeScalars
        var currentIndex = scalars.startIndex
        var remainingOffset = runeOffset
        while remainingOffset > 0, currentIndex < scalars.endIndex {
            currentIndex = scalars.index(after: currentIndex)
            remainingOffset -= 1
        }
        let rawStart = currentIndex

        var rawEnd = rawStart
        var remainingLength = runeLength
        while remainingLength > 0, rawEnd < scalars.endIndex {
            rawEnd = scalars.index(after: rawEnd)
            remainingLength -= 1
        }

        if rawStart == rawEnd {
            let aligned = Self.alignDownToCharacterBoundary(rawStart, in: text)
            return aligned..<aligned
        }

        let alignedStart = Self.alignDownToCharacterBoundary(rawStart, in: text)
        let alignedEnd = Self.alignUpToCharacterBoundary(rawEnd, in: text)
        return alignedStart..<alignedEnd
    }

    private static func alignDownToCharacterBoundary(
        _ index: String.UnicodeScalarView.Index,
        in text: String
    ) -> String.Index {
        if index == text.endIndex {
            return text.endIndex
        }
        let scalars = text.unicodeScalars
        var cursor = index
        while cursor > scalars.startIndex, String.Index(cursor, within: text) == nil {
            cursor = scalars.index(before: cursor)
        }
        return String.Index(cursor, within: text) ?? text.startIndex
    }

    private static func alignUpToCharacterBoundary(
        _ index: String.UnicodeScalarView.Index,
        in text: String
    ) -> String.Index {
        if index == text.endIndex {
            return text.endIndex
        }
        let scalars = text.unicodeScalars
        var cursor = index
        while cursor < scalars.endIndex, String.Index(cursor, within: text) == nil {
            cursor = scalars.index(after: cursor)
        }
        return String.Index(cursor, within: text) ?? text.endIndex
    }
}

/// One identifier occurrence inside a parsed formula expression paired with its source span.
public struct DashboardFormulaIdentifierReference: Sendable, Hashable {
    public let name: String
    public let span: DashboardFormulaSpan

    public init(name: String, span: DashboardFormulaSpan) {
        self.name = name
        self.span = span
    }
}

/// Abstract syntax tree node for a parsed dashboard formula expression.
public indirect enum DashboardFormulaExpression: Sendable, Hashable {
    case number(value: Double, raw: String, span: DashboardFormulaSpan)
    case queryReference(name: String, span: DashboardFormulaSpan)
    case unary(operator: DashboardFormulaOperator, operand: DashboardFormulaExpression, operatorPosition: Int)
    case binary(
        operator: DashboardFormulaOperator,
        left: DashboardFormulaExpression,
        right: DashboardFormulaExpression,
        operatorPosition: Int
    )

    /// Rune-based source span covering this entire expression subtree.
    public var span: DashboardFormulaSpan {
        var leftEdge = self
        while true {
            switch leftEdge {
            case .number(_, _, let numberSpan):
                return computeSpan(startOffset: numberSpan.runeOffset)
            case .queryReference(_, let refSpan):
                return computeSpan(startOffset: refSpan.runeOffset)
            case .unary(_, _, let operatorPosition):
                return computeSpan(startOffset: operatorPosition)
            case .binary(_, let left, _, _):
                leftEdge = left
            }
        }
    }

    /// Canonical parenthesized string representation matching `sdk/go/dashboard/formula`'s `Expr.String()`.
    public var canonicalDescription: String {
        enum Frame {
            case visit(DashboardFormulaExpression)
            case emitText(String)
        }

        var output = ""
        var stack: [Frame] = [.visit(self)]
        while let frame = stack.popLast() {
            switch frame {
            case .emitText(let text):
                output.append(text)
            case .visit(let node):
                switch node {
                case .number(let value, _, _):
                    output.append(DashboardFormulaNumberFormatter.formatCanonical(value))
                case .queryReference(let name, _):
                    output.append(name)
                case .unary(let op, let operand, _):
                    stack.append(.emitText(")"))
                    stack.append(.visit(operand))
                    stack.append(.emitText("(\(op.rawValue)"))
                case .binary(let op, let left, let right, _):
                    stack.append(.emitText(")"))
                    stack.append(.visit(right))
                    stack.append(.emitText(" \(op.rawValue) "))
                    stack.append(.visit(left))
                    stack.append(.emitText("("))
                }
            }
        }
        return output
    }

    /// Distinct identifier names referenced by this expression in left-to-right first-appearance order.
    public var referencedIdentifiers: [String] {
        var seen: Set<String> = []
        var references: [String] = []
        for occurrence in identifierOccurrences where seen.insert(occurrence.name).inserted {
            references.append(occurrence.name)
        }
        return references
    }

    /// All identifier occurrences in left-to-right source order, retaining each occurrence's rune span.
    public var identifierOccurrences: [DashboardFormulaIdentifierReference] {
        var occurrences: [DashboardFormulaIdentifierReference] = []
        var stack: [DashboardFormulaExpression] = [self]
        while let node = stack.popLast() {
            switch node {
            case .number:
                break
            case .queryReference(let name, let refSpan):
                occurrences.append(DashboardFormulaIdentifierReference(name: name, span: refSpan))
            case .unary(_, let operand, _):
                stack.append(operand)
            case .binary(_, let left, let right, _):
                stack.append(right)
                stack.append(left)
            }
        }
        return occurrences
    }

    /// Reports whether this expression contains any division operator.
    public var hasDivision: Bool {
        var stack: [DashboardFormulaExpression] = [self]
        while let node = stack.popLast() {
            switch node {
            case .number, .queryReference:
                break
            case .unary(_, let operand, _):
                stack.append(operand)
            case .binary(let op, let left, let right, _):
                if op == .divide {
                    return true
                }
                stack.append(right)
                stack.append(left)
            }
        }
        return false
    }

    private func computeSpan(startOffset: Int) -> DashboardFormulaSpan {
        var rightEdge = self
        while true {
            switch rightEdge {
            case .number(_, _, let numberSpan):
                let endOffset = max(numberSpan.runeOffset + numberSpan.runeLength, startOffset)
                return DashboardFormulaSpan(runeOffset: startOffset, runeLength: endOffset - startOffset)
            case .queryReference(_, let refSpan):
                let endOffset = max(refSpan.runeOffset + refSpan.runeLength, startOffset)
                return DashboardFormulaSpan(runeOffset: startOffset, runeLength: endOffset - startOffset)
            case .unary(_, let operand, _):
                rightEdge = operand
            case .binary(_, _, let right, _):
                rightEdge = right
            }
        }
    }
}

/// Formats finite `Double` values in canonical non-scientific decimal notation matching Go's
/// `strconv.FormatFloat(value, 'f', -1, 64)`.
internal enum DashboardFormulaNumberFormatter {
    internal static func formatCanonical(_ value: Double) -> String {
        guard value.isFinite else {
            return String(value)
        }
        let raw = String(value)
        let isNegative = raw.hasPrefix("-")
        let unsigned = isNegative ? String(raw.dropFirst()) : raw
        let (digits, decimalPosition) = extractSignificantDigits(from: unsigned)
        guard !digits.isEmpty else {
            return isNegative ? "-0" : "0"
        }
        let formattedUnsigned = assembleDecimal(digits: digits, decimalPosition: decimalPosition)
        return isNegative ? "-\(formattedUnsigned)" : formattedUnsigned
    }

    private static func extractSignificantDigits(from unsigned: String) -> (String, Int) {
        let mantissa: Substring
        let exponent: Int
        if let expIndex = unsigned.firstIndex(where: { $0 == "e" || $0 == "E" }) {
            mantissa = unsigned[..<expIndex]
            exponent = Int(unsigned[unsigned.index(after: expIndex)...]) ?? 0
        } else {
            mantissa = unsigned[...]
            exponent = 0
        }

        let intDigits: Substring
        let fracDigits: Substring
        if let dotIndex = mantissa.firstIndex(of: ".") {
            intDigits = mantissa[..<dotIndex]
            fracDigits = mantissa[mantissa.index(after: dotIndex)...]
        } else {
            intDigits = mantissa
            fracDigits = ""
        }

        var digits = String(intDigits) + String(fracDigits)
        var decimalPosition = intDigits.count + exponent
        if digits.allSatisfy({ $0 == "0" }) {
            return ("", 0)
        }
        while digits.first == "0" {
            digits.removeFirst()
            decimalPosition -= 1
        }
        return (digits, decimalPosition)
    }

    private static func assembleDecimal(digits: String, decimalPosition: Int) -> String {
        if decimalPosition <= 0 {
            var trimmed = digits
            while trimmed.last == "0" {
                trimmed.removeLast()
            }
            return "0." + String(repeating: "0", count: -decimalPosition) + trimmed
        }
        if decimalPosition >= digits.count {
            return digits + String(repeating: "0", count: decimalPosition - digits.count)
        }
        let splitIndex = digits.index(digits.startIndex, offsetBy: decimalPosition)
        let integerSlice = digits[..<splitIndex]
        var fractionSlice = String(digits[splitIndex...])
        while fractionSlice.last == "0" {
            fractionSlice.removeLast()
        }
        return fractionSlice.isEmpty ? String(integerSlice) : "\(integerSlice).\(fractionSlice)"
    }
}
