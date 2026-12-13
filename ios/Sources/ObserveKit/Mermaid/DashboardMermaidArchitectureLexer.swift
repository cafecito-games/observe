// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct ArchLineCursor {
    let scalars: [Unicode.Scalar]
    let index: MermaidSourceIndex
    let limits: DashboardMermaidLimits
    var offset: Int
    let end: Int

    var isEOF: Bool { offset >= end }

    func peek() -> Unicode.Scalar? {
        offset < end ? scalars[offset] : nil
    }

    mutating func skipSpace() {
        while offset < end, isSpaceOrTab(scalars[offset]) { offset += 1 }
    }

    mutating func readWord() -> MermaidTextSlice {
        let start = offset
        while offset < end {
            let current = scalars[offset]
            if isASCIIAlphaNum(current) || current == "_" || current == "-" {
                offset += 1
            } else {
                break
            }
        }
        return MermaidTextSlice(text: sliceScalars(scalars, start, offset), start: start, end: offset)
    }

    mutating func readID() throws -> MermaidTextSlice {
        let result = readWord()
        guard !result.text.isEmpty else {
            return MermaidTextSlice(text: "", start: result.start, end: result.start)
        }
        try MermaidSecurity.validateIdentifier(
            result.text,
            span: index.span(startOffset: result.start, endOffset: result.end),
            limits: limits,
            index: index
        )
        return result
    }

    mutating func tryReadIcon() throws -> String? {
        guard peek() == "(" else { return nil }
        let openStart = offset
        offset += 1
        let contentStart = offset
        while offset < end, scalars[offset] != ")" { offset += 1 }
        guard offset < end, scalars[offset] == ")" else {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedString,
                message: "unclosed architecture icon delimiter '('",
                span: index.span(startOffset: openStart, endOffset: openStart + 1),
                token: "("
            )
        }
        let contentEnd = offset
        offset += 1
        let (iconStart, iconEnd) = trimScalarBounds(scalars, start: contentStart, end: contentEnd)
        let icon = sliceScalars(scalars, iconStart, iconEnd)
        try MermaidSecurity.validateArchitectureIcon(
            icon,
            span: index.span(startOffset: iconStart, endOffset: iconEnd),
            limits: limits,
            index: index
        )
        return icon
    }

    mutating func tryReadQuotedString() throws -> (text: String, markdown: Bool)? {
        guard let quote = peek(), quote == "\"" || quote == "'" else { return nil }
        let openStart = offset
        offset += 1
        let contentStart = offset
        var built = String.UnicodeScalarView()
        while offset < end {
            let ch = scalars[offset]
            if ch == "\\", offset + 1 < end {
                let next = scalars[offset + 1]
                if next == "\"" || next == "'" || next == "\\" {
                    built.append(next)
                } else if next == "n" {
                    built.append("\n")
                } else {
                    built.append("\\")
                    built.append(next)
                }
                offset += 2
                continue
            }
            if ch == quote {
                offset += 1
                var raw = String(built)
                var isMarkdown = false
                if quote == "\"", raw.hasPrefix("`"), raw.hasSuffix("`"), raw.count >= 2 {
                    isMarkdown = true
                    raw = String(raw.dropFirst().dropLast())
                }
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                return (normalized, isMarkdown)
            }
            built.append(ch)
            offset += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed quoted string in architecture diagram",
            span: index.span(startOffset: openStart, endOffset: openStart + 1),
            token: String(quote)
        )
    }

    mutating func tryReadBracketLabel() throws -> (text: String, markdown: Bool)? {
        guard peek() == "[" else { return nil }
        let openStart = offset
        offset += 1
        if let quote = peek(), quote == "\"" || quote == "'" {
            guard let quoted = try tryReadQuotedString() else { return nil }
            guard peek() == "]" else {
                throw DashboardMermaidDiagnostic(
                    kind: .unclosedString,
                    message: "unclosed architecture bracket label",
                    span: index.span(startOffset: openStart, endOffset: openStart + 1),
                    token: "["
                )
            }
            offset += 1
            return quoted
        }
        let contentStart = offset
        while offset < end, scalars[offset] != "]", scalars[offset] != "[" { offset += 1 }
        guard offset < end, scalars[offset] == "]" else {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedString,
                message: "unclosed architecture bracket label",
                span: index.span(startOffset: openStart, endOffset: openStart + 1),
                token: "["
            )
        }
        let contentEnd = offset
        offset += 1
        let raw = sliceScalars(scalars, contentStart, contentEnd).trimmingCharacters(in: .whitespaces)
        guard !raw.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "architecture label cannot be empty",
                span: index.span(startOffset: openStart, endOffset: contentEnd + 1),
                token: "[]"
            )
        }
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            raw,
            baseOffset: contentStart,
            index: index,
            limits: limits
        )
        return (normalized, false)
    }
}
