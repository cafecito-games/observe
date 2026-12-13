// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidStateParser {
    mutating func parseAccDescr(lineIndex: Int, start: Int, codeEnd: Int) throws -> Int {
        let scalars = prep.index.scalars
        var cursor = start + 8
        while cursor < codeEnd, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        if cursor < codeEnd, scalars[cursor] == ":" {
            cursor += 1
            while cursor < codeEnd, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
            accDescr = try MermaidSecurity.validateAndNormalizeText(
                sliceScalars(scalars, cursor, codeEnd),
                baseOffset: cursor,
                index: prep.index,
                limits: limits
            )
            return lineIndex + 1
        }
        if cursor < codeEnd, scalars[cursor] == "{" {
            let contentStart = cursor + 1
            for scan in contentStart..<scalars.count where scalars[scan] == "}" {
                let raw = sliceScalars(scalars, contentStart, scan).trimmingCharacters(in: .whitespacesAndNewlines)
                accDescr = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: prep.index,
                    limits: limits
                )
                var nextLine = lineIndex
                while nextLine < prep.lines.count, prep.lines[nextLine].end < scan { nextLine += 1 }
                return nextLine + 1
            }
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed accDescr block",
                span: prep.index.span(startOffset: start, endOffset: start + 8),
                token: "accDescr"
            )
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected ':' or '{' after accDescr",
            span: prep.index.span(startOffset: start, endOffset: codeEnd),
            token: "accDescr"
        )
    }

    mutating func tryParseNote(lineIndex: Int, start: Int, end: Int) throws -> Int? {
        let scalars = prep.index.scalars
        guard hasASCIIFoldPrefix(scalars, at: start, lowerPrefix: "note"),
            start + 4 < end, isSpaceOrTab(scalars[start + 4])
        else { return nil }

        try MermaidPreprocessor.scanLineForRawHTMLOrExternal(
            scalars: scalars, start: start, end: end, index: prep.index)
        var cursor = start + 4
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }

        if cursor < end, scalars[cursor] == "\"" {
            return try parseFloatingNote(lineIndex: lineIndex, start: start, cursor: cursor, end: end)
        }
        return try parseAttachedNote(lineIndex: lineIndex, start: start, cursor: cursor, end: end)
    }

    private mutating func parseFloatingNote(lineIndex: Int, start: Int, cursor: Int, end: Int) throws -> Int {
        let scalars = prep.index.scalars
        let (text, afterQuote) = try Self.parseQuotedString(
            scalars: scalars,
            openPos: cursor,
            end: end,
            index: prep.index,
            limits: limits
        )
        let (asStart, asEnd) = trimScalarBounds(scalars, start: afterQuote, end: end)
        let rest = sliceScalars(scalars, asStart, asEnd)
        let lowerRest = rest.lowercased()
        guard lowerRest.hasPrefix("as ") || lowerRest.hasPrefix("as\t") else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected 'as <id>' in floating note",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: rest
            )
        }
        let targetID = String(rest.dropFirst(2)).trimmingCharacters(in: .whitespaces)
        guard Self.isValidStateID(targetID) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid floating note identifier",
                span: prep.index.span(startOffset: asStart, endOffset: asEnd),
                token: targetID
            )
        }
        let targetSpan = prep.index.span(startOffset: asStart, endOffset: asEnd)
        try MermaidSecurity.validateIdentifier(targetID, span: targetSpan, limits: limits, index: prep.index)
        notes.append(
            DashboardMermaidStateNote(
                target: targetID,
                side: "",
                text: text,
                floating: true,
                span: prep.index.span(startOffset: start, endOffset: end)
            )
        )
        return lineIndex + 1
    }

    private mutating func parseAttachedNote(lineIndex: Int, start: Int, cursor: Int, end: Int) throws -> Int {
        let scalars = prep.index.scalars
        let (side, scanStart) = try parseNoteSide(start: start, cursor: cursor, end: end)
        var scan = scanStart
        while scan < end, isSpaceOrTab(scalars[scan]) { scan += 1 }

        if let colonPos = (scan..<end).first(where: { scalars[$0] == ":" }) {
            let targetID = try parseValidNoteTarget(start: scan, end: colonPos)
            let (textStart, textEnd) = trimScalarBounds(scalars, start: colonPos + 1, end: end)
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                sliceScalars(scalars, textStart, textEnd),
                baseOffset: textStart,
                index: prep.index,
                limits: limits
            )
            notes.append(
                DashboardMermaidStateNote(
                    target: targetID,
                    side: side,
                    text: normalized,
                    floating: false,
                    span: prep.index.span(startOffset: start, endOffset: end)
                )
            )
            return lineIndex + 1
        }

        let targetID = try parseValidNoteTarget(start: scan, end: end)
        return try parseMultilineNoteBody(lineIndex: lineIndex, start: start, end: end, targetID: targetID, side: side)
    }

    private func parseNoteSide(start: Int, cursor: Int, end: Int) throws -> (String, Int) {
        let scalars = prep.index.scalars
        let isLeft =
            hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "left of")
            && cursor + 7 < end && isSpaceOrTab(scalars[cursor + 7])
        if isLeft { return ("left", cursor + 7) }
        let isRight =
            hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "right of")
            && cursor + 8 < end && isSpaceOrTab(scalars[cursor + 8])
        if isRight { return ("right", cursor + 8) }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected 'left of', 'right of', or quoted floating note after 'note'",
            span: prep.index.span(startOffset: start, endOffset: end),
            token: "note"
        )
    }

    private func parseValidNoteTarget(start: Int, end: Int) throws -> String {
        let (targetStart, targetEnd) = trimScalarBounds(prep.index.scalars, start: start, end: end)
        let targetID = prep.index.slice(targetStart, targetEnd)
        guard Self.isValidStateID(targetID) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid note target state",
                span: prep.index.span(startOffset: targetStart, endOffset: targetEnd),
                token: targetID
            )
        }
        return targetID
    }

    private mutating func parseMultilineNoteBody(
        lineIndex: Int,
        start: Int,
        end: Int,
        targetID: String,
        side: String
    ) throws -> Int {
        let scalars = prep.index.scalars
        var noteLines: [String] = []
        var bodyStartOffset = end
        var scanLine = lineIndex + 1
        var foundEnd = false
        while scanLine < prep.lines.count {
            let currentLine = prep.lines[scanLine]
            let trimmed = sliceScalars(scalars, currentLine.trimStart, currentLine.trimEnd)
                .trimmingCharacters(in: .whitespaces)
            if trimmed.lowercased() == "end note" {
                foundEnd = true
                break
            }
            if noteLines.isEmpty { bodyStartOffset = currentLine.trimStart }
            noteLines.append(trimmed)
            scanLine += 1
        }
        guard foundEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed multi-line note block (missing 'end note')",
                span: prep.index.span(startOffset: start, endOffset: start + 4),
                token: "note"
            )
        }
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            noteLines.joined(separator: "\n"),
            baseOffset: bodyStartOffset,
            index: prep.index,
            limits: limits
        )
        notes.append(
            DashboardMermaidStateNote(
                target: targetID,
                side: side,
                text: normalized,
                floating: false,
                span: prep.index.span(startOffset: start, endOffset: prep.lines[scanLine].trimEnd)
            )
        )
        return scanLine + 1
    }

    // MARK: - Lex Helpers

    static func findTransitionArrow(scalars: [Unicode.Scalar], start: Int, end: Int) -> Int? {
        var inQuote = false
        var cursor = start
        while cursor + 2 < end {
            let ch = scalars[cursor]
            if inQuote {
                if ch == "\\", cursor + 1 < end {
                    cursor += 2
                    continue
                }
                if ch == "\"" { inQuote = false }
            } else if ch == "\"" {
                inQuote = true
            } else if ch == ":" {
                return nil
            } else if ch == "-", scalars[cursor + 1] == "-", scalars[cursor + 2] == ">" {
                return cursor
            }
            cursor += 1
        }
        return nil
    }

    static func findSingleColon(scalars: [Unicode.Scalar], start: Int, end: Int) -> Int? {
        var cursor = start
        while cursor < end {
            if scalars[cursor] == ":" {
                if cursor + 2 < end, scalars[cursor + 1] == ":", scalars[cursor + 2] == ":" {
                    cursor += 3
                    continue
                }
                return cursor
            }
            cursor += 1
        }
        return nil
    }

    static func parseEndpoint(
        scalars: [Unicode.Scalar],
        start: Int,
        end: Int,
        index: MermaidSourceIndex,
        limits: DashboardMermaidLimits
    ) throws -> StateParsedEndpoint {
        let (trimStart, trimEnd) = trimScalarBounds(scalars, start: start, end: end)
        guard trimStart < trimEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "missing state identifier",
                span: index.span(startOffset: start, endOffset: end)
            )
        }
        let isStarToken =
            trimEnd - trimStart == 3 && scalars[trimStart] == "["
            && scalars[trimStart + 1] == "*" && scalars[trimStart + 2] == "]"
        if isStarToken {
            return StateParsedEndpoint(
                id: "[*]",
                isStar: true,
                classes: [],
                span: index.span(startOffset: trimStart, endOffset: trimEnd)
            )
        }

        let raw = sliceScalars(scalars, trimStart, trimEnd)
        let parts = raw.components(separatedBy: ":::")
        let id = parts[0].trimmingCharacters(in: .whitespaces)
        guard isValidStateID(id) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid state identifier \"\(raw)\"",
                span: index.span(startOffset: trimStart, endOffset: trimEnd),
                token: raw
            )
        }
        let idSpan = index.span(startOffset: trimStart, endOffset: trimStart + id.unicodeScalars.count)
        try MermaidSecurity.validateIdentifier(id, span: idSpan, limits: limits, index: index)
        let parsedClasses = try parseEndpointClasses(
            parts: Array(parts.dropFirst()),
            span: index.span(startOffset: trimStart, endOffset: trimEnd),
            limits: limits,
            index: index
        )
        return StateParsedEndpoint(id: id, isStar: false, classes: parsedClasses, span: idSpan)
    }

    private static func parseEndpointClasses(
        parts: [String],
        span: DashboardMermaidSpan,
        limits: DashboardMermaidLimits,
        index: MermaidSourceIndex
    ) throws -> [String] {
        var parsedClasses: [String] = []
        for clsPart in parts {
            let cls = clsPart.trimmingCharacters(in: .whitespaces)
            guard !cls.isEmpty else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected class name after ':::'",
                    span: span,
                    token: ":::"
                )
            }
            try MermaidSecurity.validateIdentifier(cls, span: span, limits: limits, index: index)
            parsedClasses.append(cls)
        }
        return parsedClasses
    }

    static func isValidStateID(_ id: String) -> Bool {
        guard !id.isEmpty else { return false }
        for scalar in id.unicodeScalars
        where !isASCIIAlphaNum(scalar) && scalar != "_" && scalar != "-" && scalar != "." {
            return false
        }
        return true
    }

    static func parseQuotedString(
        scalars: [Unicode.Scalar],
        openPos: Int,
        end: Int,
        index: MermaidSourceIndex,
        limits: DashboardMermaidLimits
    ) throws -> (text: String, nextOffset: Int) {
        guard openPos < end, scalars[openPos] == "\"" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected opening quote",
                span: index.span(startOffset: openPos, endOffset: min(openPos + 1, end))
            )
        }
        let contentStart = openPos + 1
        var built = String.UnicodeScalarView()
        var cursor = contentStart
        while cursor < end {
            let ch = scalars[cursor]
            if ch == "\\", cursor + 1 < end {
                let next = scalars[cursor + 1]
                if next == "\"" || next == "\\" {
                    built.append(next)
                } else if next == "n" {
                    built.append("\n")
                } else {
                    built.append("\\")
                    built.append(next)
                }
                cursor += 2
                continue
            }
            if ch == "\"" {
                var raw = String(built)
                if raw.hasPrefix("`"), raw.hasSuffix("`"), raw.count >= 2 { raw = String(raw.dropFirst().dropLast()) }
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: index,
                    limits: limits
                )
                return (normalized, cursor + 1)
            }
            built.append(ch)
            cursor += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed quoted string in state diagram",
            span: index.span(startOffset: openPos, endOffset: openPos + 1),
            token: "\""
        )
    }
}
