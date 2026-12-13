// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct MermaidTextSlice {
    let text: String
    let start: Int
    let end: Int
}

internal struct ParsedFlowchartEdgeOp {
    var explicitID: String
    var idSpan: DashboardMermaidSpan
    var stroke: String
    var arrowType: String
    var length: Int
    var label: DashboardMermaidLabel?
    var span: DashboardMermaidSpan
}

internal struct FlowchartBracketSpec {
    let open: String
    let close: String
    let shape: String
}

internal struct MermaidFlowchartCursor {
    let scalars: [Unicode.Scalar]
    let index: MermaidSourceIndex
    let limits: DashboardMermaidLimits
    var offset: Int

    var isEOF: Bool { offset >= scalars.count }

    func peek() -> Unicode.Scalar? {
        offset < scalars.count ? scalars[offset] : nil
    }

    func peekAt(_ delta: Int) -> Unicode.Scalar? {
        let pos = offset + delta
        return (pos >= 0 && pos < scalars.count) ? scalars[pos] : nil
    }

    mutating func skipHorizontalSpace() {
        while offset < scalars.count, isSpaceOrTab(scalars[offset]) { offset += 1 }
    }

    func atStatementEnd() -> Bool {
        guard offset < scalars.count else { return true }
        let ch = scalars[offset]
        if ch == "\n" || ch == "\r" || ch == ";" { return true }
        return ch == "%" && peekAt(1) == "%"
    }

    mutating func skipToEndOfLine() {
        while offset < scalars.count, scalars[offset] != "\n", scalars[offset] != "\r" { offset += 1 }
    }

    mutating func skipBlankAndComments() {
        while offset < scalars.count {
            let ch = scalars[offset]
            if ch == " " || ch == "\t" || ch == "\n" || ch == "\r" || ch == ";" {
                offset += 1
                continue
            }
            if ch == "%", peekAt(1) == "%" {
                skipToEndOfLine()
                continue
            }
            break
        }
    }

    mutating func readRestOfStatementRaw() -> MermaidTextSlice {
        let start = offset
        var end = start
        var inDouble = false
        while end < scalars.count {
            let ch = scalars[end]
            if inDouble {
                if ch == "\\", end + 1 < scalars.count {
                    end += 2
                    continue
                }
                if ch == "\"" { inDouble = false }
                end += 1
                continue
            }
            if ch == "\"" {
                inDouble = true
                end += 1
                continue
            }
            if ch == "\n" || ch == "\r" || ch == ";" { break }
            if ch == "%", end + 1 < scalars.count, scalars[end + 1] == "%" { break }
            end += 1
        }
        offset = end
        let (trimStart, trimEnd) = trimScalarBounds(scalars, start: start, end: end)
        return MermaidTextSlice(text: sliceScalars(scalars, trimStart, trimEnd), start: trimStart, end: trimEnd)
    }

    func peekKeyword(_ keyword: String) -> Bool {
        guard hasScalarPrefix(scalars, at: offset, prefix: keyword) else { return false }
        let after = offset + keyword.unicodeScalars.count
        guard after < scalars.count else { return true }
        let next = scalars[after]
        return !isASCIIAlphaNum(next) && next != "_" && next != "-"
    }

    mutating func readIdentifier() throws -> MermaidTextSlice {
        let start = offset
        guard start < scalars.count, Self.isIDStart(scalars[start]) else {
            return MermaidTextSlice(text: "", start: start, end: start)
        }
        var end = start
        while end < scalars.count {
            let ch = scalars[end]
            if isASCIIAlphaNum(ch) || ch == "_" {
                end += 1
                continue
            }
            if ch == "-" || ch == ".", end + 1 < scalars.count, isASCIIAlphaNum(scalars[end + 1]) {
                end += 1
                continue
            }
            break
        }
        let identifier = sliceScalars(scalars, start, end)
        offset = end
        try MermaidSecurity.validateIdentifier(
            identifier,
            span: index.span(startOffset: start, endOffset: end),
            limits: limits,
            index: index
        )
        return MermaidTextSlice(text: identifier, start: start, end: end)
    }

    static func isIDStart(_ scalar: Unicode.Scalar) -> Bool {
        isASCIIAlphaNum(scalar) || scalar == "_"
    }

    mutating func readQuotedOrMarkdownString() throws -> DashboardMermaidLabel {
        if hasScalarPrefix(scalars, at: offset, prefix: "\"`") {
            return try readMarkdownString()
        }
        return try readDoubleQuotedString()
    }

    private mutating func readMarkdownString() throws -> DashboardMermaidLabel {
        let openStart = offset
        let contentStart = openStart + 2
        var scan = contentStart
        while scan + 1 < scalars.count {
            if scalars[scan] == "`", scalars[scan + 1] == "\"" {
                let raw = sliceScalars(scalars, contentStart, scan)
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                offset = scan + 2
                return DashboardMermaidLabel(text: normalized, kind: .markdown)
            }
            scan += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed markdown string label",
            span: index.span(startOffset: openStart, endOffset: openStart + 2),
            token: "\"`"
        )
    }

    private mutating func readDoubleQuotedString() throws -> DashboardMermaidLabel {
        let openStart = offset
        let contentStart = openStart + 1
        var built = String.UnicodeScalarView()
        var scan = contentStart
        while scan < scalars.count {
            let ch = scalars[scan]
            if ch == "\\", scan + 1 < scalars.count {
                let next = scalars[scan + 1]
                if next == "\"" || next == "\\" {
                    built.append(next)
                } else if next == "n" {
                    built.append("\n")
                } else {
                    built.append("\\")
                    built.append(next)
                }
                scan += 2
                continue
            }
            if ch == "\"" {
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    String(built),
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                offset = scan + 1
                return DashboardMermaidLabel(text: normalized, kind: .string)
            }
            built.append(ch)
            scan += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed quoted string",
            span: index.span(startOffset: openStart, endOffset: openStart + 1),
            token: "\""
        )
    }
}

extension MermaidFlowchartCursor {
    private static let bracketSpecs: [FlowchartBracketSpec] = [
        FlowchartBracketSpec(open: "(((", close: ")))", shape: "doublecircle"),
        FlowchartBracketSpec(open: "((", close: "))", shape: "circle"),
        FlowchartBracketSpec(open: "([", close: "])", shape: "stadium"),
        FlowchartBracketSpec(open: "(-", close: "-)", shape: "ellipse"),
        FlowchartBracketSpec(open: "[[", close: "]]", shape: "subroutine"),
        FlowchartBracketSpec(open: "[(", close: ")]", shape: "cylinder"),
        FlowchartBracketSpec(open: "{{", close: "}}", shape: "hexagon"),
        FlowchartBracketSpec(open: "[", close: "]", shape: "square"),
        FlowchartBracketSpec(open: "(", close: ")", shape: "round"),
        FlowchartBracketSpec(open: "{", close: "}", shape: "diamond"),
        FlowchartBracketSpec(open: ">", close: "]", shape: "odd"),
    ]

    mutating func tryReadBracketShape() throws -> (shape: String, label: DashboardMermaidLabel)? {
        guard let ch = peek(), ch == "[" || ch == "(" || ch == "{" || ch == ">" else { return nil }
        if hasScalarPrefix(scalars, at: offset, prefix: "[/") {
            return try readSlashBracketShape(
                open: "[/",
                pairA: ("/]", "lean_right"),
                pairB: ("\\]", "trapezoid")
            )
        }
        if hasScalarPrefix(scalars, at: offset, prefix: "[\\") {
            return try readSlashBracketShape(
                open: "[\\",
                pairA: ("\\]", "lean_left"),
                pairB: ("/]", "inv_trapezoid")
            )
        }
        for spec in Self.bracketSpecs where hasScalarPrefix(scalars, at: offset, prefix: spec.open) {
            return try readDelimitedBracket(spec: spec)
        }
        return nil
    }

    private mutating func readSlashBracketShape(
        open: String,
        pairA: (close: String, shape: String),
        pairB: (close: String, shape: String)
    ) throws -> (String, DashboardMermaidLabel) {
        let openStart = offset
        let openLen = open.unicodeScalars.count
        offset += openLen

        if peek() == "\"" {
            let label = try readQuotedOrMarkdownString()
            if hasScalarPrefix(scalars, at: offset, prefix: pairA.close) {
                offset += pairA.close.unicodeScalars.count
                return (pairA.shape, label)
            }
            if hasScalarPrefix(scalars, at: offset, prefix: pairB.close) {
                offset += pairB.close.unicodeScalars.count
                return (pairB.shape, label)
            }
            throw unclosedDelimiterError(openStart: openStart, open: open)
        }

        let contentStart = offset
        var scan = contentStart
        while scan < scalars.count, scalars[scan] != "\n", scalars[scan] != "\r" {
            for candidate in [pairA, pairB] where hasScalarPrefix(scalars, at: scan, prefix: candidate.close) {
                let raw = sliceScalars(scalars, contentStart, scan).trimmingCharacters(in: .whitespaces)
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                offset = scan + candidate.close.unicodeScalars.count
                return (candidate.shape, DashboardMermaidLabel(text: normalized, kind: .text))
            }
            scan += 1
        }
        throw unclosedDelimiterError(openStart: openStart, open: open)
    }

    private mutating func readDelimitedBracket(spec: FlowchartBracketSpec) throws -> (String, DashboardMermaidLabel) {
        let openStart = offset
        offset += spec.open.unicodeScalars.count
        let closeLen = spec.close.unicodeScalars.count

        if peek() == "\"" {
            let label = try readQuotedOrMarkdownString()
            guard hasScalarPrefix(scalars, at: offset, prefix: spec.close) else {
                throw unclosedDelimiterError(openStart: openStart, open: spec.open)
            }
            offset += closeLen
            return (spec.shape, label)
        }

        let contentStart = offset
        var scan = contentStart
        while scan < scalars.count, scalars[scan] != "\n", scalars[scan] != "\r" {
            if hasScalarPrefix(scalars, at: scan, prefix: spec.close) {
                let raw = sliceScalars(scalars, contentStart, scan).trimmingCharacters(in: .whitespaces)
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                offset = scan + closeLen
                return (spec.shape, DashboardMermaidLabel(text: normalized, kind: .text))
            }
            scan += 1
        }
        throw unclosedDelimiterError(openStart: openStart, open: spec.open)
    }

    private func unclosedDelimiterError(openStart: Int, open: String) -> DashboardMermaidDiagnostic {
        DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed flowchart node label delimiter \"\(open)\"",
            span: index.span(startOffset: openStart, endOffset: openStart + open.unicodeScalars.count),
            token: open
        )
    }
}
