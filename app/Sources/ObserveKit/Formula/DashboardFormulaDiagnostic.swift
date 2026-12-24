// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Distinguishes client-side formula hints from authoritative server dry-run validation findings.
public enum DashboardFormulaDiagnosticSource: String, Sendable, Hashable, Codable {
    case local
}

/// Stable machine-readable diagnostic kind matching the Go dashboard formula contract.
public enum DashboardFormulaDiagnosticKind: String, Sendable, Hashable, CaseIterable, Codable {
    case empty
    case tooLong = "too_long"
    case maxDepthExceeded = "max_depth_exceeded"
    case confusableCharacter = "confusable_character"
    case unexpectedCharacter = "unexpected_character"
    case malformedNumber = "malformed_number"
    case numberOutOfRange = "number_out_of_range"
    case unsupportedFunctionCall = "unsupported_function_call"
    case emptyParentheses = "empty_parentheses"
    case unclosedParenthesis = "unclosed_parenthesis"
    case unexpectedEndOfInput = "unexpected_end_of_input"
    case unexpectedToken = "unexpected_token"
    case divisionByZero = "division_by_zero"
    case constantOverflow = "constant_overflow"
    case invalidFormulaName = "invalid_formula_name"
    case reservedName = "reserved_name"
    case nameCollision = "name_collision"
    case undeclaredReference = "undeclared_reference"
    case referenceCycle = "reference_cycle"
    case noDeclaredQuery = "no_declared_query"
}

/// Structured diagnostic produced by the local Swift formula parser, folder, or board linter.
public struct DashboardFormulaDiagnostic: Error, Sendable, Hashable, LocalizedError {
    /// Sentinel matching Go's `formula.NoPosition` for expression-wide diagnostics without a span.
    public static let noPosition = -1

    public let kind: DashboardFormulaDiagnosticKind
    public let message: String
    public let span: DashboardFormulaSpan?
    public let identifier: String?
    public let cyclePath: [String]?
    public let source: DashboardFormulaDiagnosticSource

    /// Zero-based Unicode scalar offset of the offending span, or `-1` when non-positional.
    public var runeOffset: Int {
        span?.runeOffset ?? Self.noPosition
    }

    /// Unicode scalar count of the offending span, or `0` when non-positional.
    public var runeLength: Int {
        span?.runeLength ?? 0
    }

    public var errorDescription: String? {
        if let span {
            return "\(message) at position \(span.runeOffset)"
        }
        return message
    }

    public init(
        kind: DashboardFormulaDiagnosticKind,
        message: String,
        span: DashboardFormulaSpan? = nil,
        identifier: String? = nil,
        cyclePath: [String]? = nil,
        source: DashboardFormulaDiagnosticSource = .local
    ) {
        self.kind = kind
        self.message = message
        self.span = span
        self.identifier = identifier
        self.cyclePath = cyclePath
        self.source = source
    }

    /// Safely resolves this diagnostic's rune span to a `Character`-aligned range in `text`.
    public func stringRange(in text: String) -> Range<String.Index>? {
        span?.stringRange(in: text)
    }
}
