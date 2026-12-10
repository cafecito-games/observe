// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Pure, bounded recursive-descent parser for the Observe dashboard formula grammar.
///
/// Mirrors `sdk/go/dashboard/formula`: enforces the 4096 UTF-8 byte cap before scanning, caps
/// parenthesized nesting depth at 64, supports `+`, `-`, `*`, `/`, unary `-`, parentheses,
/// decimal/exponent literals, and identifiers, and rejects function-call syntax.
public enum DashboardFormulaParser: Sendable {
    /// Maximum accepted formula length in UTF-8 bytes.
    public static let maxExpressionBytes = 4096
    /// Maximum accepted parenthesized nesting depth.
    public static let maxNestingDepth = 64

    /// Parses `input` into a ``DashboardFormulaExpression`` AST or throws a ``DashboardFormulaDiagnostic``.
    public static func parse(_ input: String) throws -> DashboardFormulaExpression {
        if input.utf8.count > maxExpressionBytes {
            throw DashboardFormulaDiagnostic(
                kind: .tooLong,
                message: "formula exceeds maximum length of \(maxExpressionBytes) bytes"
            )
        }
        if input.unicodeScalars.allSatisfy(\.properties.isWhitespace) {
            throw DashboardFormulaDiagnostic(
                kind: .empty,
                message: "formula expression is empty"
            )
        }

        let tokens = try DashboardFormulaLexer.tokenize(input)
        var state = ParserState(tokens: tokens)
        let expression = try state.parseExpression(depth: 0)
        let trailing = state.peek()
        if trailing.kind != .endOfInput {
            let span = DashboardFormulaSpan(runeOffset: trailing.position, runeLength: trailing.length)
            if trailing.kind == .leftParen {
                throw DashboardFormulaDiagnostic(
                    kind: .unsupportedFunctionCall,
                    message: "unexpected \"\(trailing.text)\" (functions are not supported)",
                    span: span
                )
            }
            throw DashboardFormulaDiagnostic(
                kind: .unexpectedToken,
                message: "unexpected token \"\(trailing.text)\"",
                span: span
            )
        }
        return expression
    }

    /// Parses and constant-folds `input`, rejecting constant division by zero and non-finite overflows.
    public static func parseAndFold(_ input: String) throws -> DashboardFormulaExpression {
        let parsed = try parse(input)
        return try DashboardFormulaFolder.fold(parsed)
    }

    private struct ParserState {
        let tokens: [DashboardFormulaToken]
        var cursor = 0

        func peek() -> DashboardFormulaToken {
            guard cursor < tokens.count else {
                return DashboardFormulaToken(kind: .endOfInput, text: "", position: 0, length: 0)
            }
            return tokens[cursor]
        }

        @discardableResult
        mutating func advance() -> DashboardFormulaToken {
            let current = peek()
            if cursor < tokens.count {
                cursor += 1
            }
            return current
        }

        mutating func parseExpression(depth: Int) throws -> DashboardFormulaExpression {
            var left = try parseTerm(depth: depth)
            while true {
                let current = peek()
                guard current.kind == .plus || current.kind == .minus else {
                    break
                }
                advance()
                let op: DashboardFormulaOperator = current.kind == .minus ? .subtract : .add
                let right = try parseTerm(depth: depth)
                left = .binary(operator: op, left: left, right: right, operatorPosition: current.position)
            }
            return left
        }

        mutating func parseTerm(depth: Int) throws -> DashboardFormulaExpression {
            var left = try parseFactor(depth: depth)
            while true {
                let current = peek()
                guard current.kind == .star || current.kind == .slash else {
                    break
                }
                advance()
                let op: DashboardFormulaOperator = current.kind == .slash ? .divide : .multiply
                let right = try parseFactor(depth: depth)
                left = .binary(operator: op, left: left, right: right, operatorPosition: current.position)
            }
            return left
        }

        mutating func parseFactor(depth: Int) throws -> DashboardFormulaExpression {
            if peek().kind == .minus {
                let opToken = advance()
                let operand = try parsePrimary(depth: depth)
                return .unary(operator: .subtract, operand: operand, operatorPosition: opToken.position)
            }
            return try parsePrimary(depth: depth)
        }

        mutating func parsePrimary(depth: Int) throws -> DashboardFormulaExpression {
            let current = peek()
            switch current.kind {
            case .number:
                return try parseNumberPrimary(current)
            case .identifier:
                return try parseIdentifierPrimary(current)
            case .leftParen:
                return try parseParenthesizedPrimary(current, depth: depth)
            case .endOfInput:
                throw DashboardFormulaDiagnostic(
                    kind: .unexpectedEndOfInput,
                    message: "unexpected end of formula",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: 0)
                )
            case .plus, .minus, .star, .slash, .rightParen, .comma:
                throw DashboardFormulaDiagnostic(
                    kind: .unexpectedToken,
                    message: "unexpected token \"\(current.text)\"",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: current.length)
                )
            }
        }

        private mutating func parseNumberPrimary(
            _ current: DashboardFormulaToken
        ) throws -> DashboardFormulaExpression {
            advance()
            guard let value = Double(current.text), value.isFinite else {
                throw DashboardFormulaDiagnostic(
                    kind: .numberOutOfRange,
                    message: "numeric literal \"\(current.text)\" out of range",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: current.length)
                )
            }
            return .number(
                value: value,
                raw: current.text,
                span: DashboardFormulaSpan(runeOffset: current.position, runeLength: current.length)
            )
        }

        private mutating func parseIdentifierPrimary(
            _ current: DashboardFormulaToken
        ) throws -> DashboardFormulaExpression {
            advance()
            let next = peek()
            if next.kind == .leftParen {
                throw DashboardFormulaDiagnostic(
                    kind: .unsupportedFunctionCall,
                    message:
                        "unexpected \"\(next.text)\" after identifier \"\(current.text)\" "
                        + "(functions are not supported)",
                    span: DashboardFormulaSpan(runeOffset: next.position, runeLength: next.length)
                )
            }
            return .queryReference(
                name: current.text,
                span: DashboardFormulaSpan(runeOffset: current.position, runeLength: current.length)
            )
        }

        private mutating func parseParenthesizedPrimary(
            _ current: DashboardFormulaToken,
            depth: Int
        ) throws -> DashboardFormulaExpression {
            if depth >= DashboardFormulaParser.maxNestingDepth {
                throw DashboardFormulaDiagnostic(
                    kind: .maxDepthExceeded,
                    message: "formula exceeds maximum nesting depth of \(DashboardFormulaParser.maxNestingDepth)",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: 1)
                )
            }
            advance()
            if peek().kind == .rightParen {
                throw DashboardFormulaDiagnostic(
                    kind: .emptyParentheses,
                    message: "empty parentheses",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: 1)
                )
            }
            let inner = try parseExpression(depth: depth + 1)
            if peek().kind != .rightParen {
                throw DashboardFormulaDiagnostic(
                    kind: .unclosedParenthesis,
                    message: "expected closing ')' for '('",
                    span: DashboardFormulaSpan(runeOffset: current.position, runeLength: 1)
                )
            }
            advance()
            return inner
        }
    }
}
