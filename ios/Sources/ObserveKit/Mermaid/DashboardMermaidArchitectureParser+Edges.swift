// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct ArchitectureParsedEnd {
    let idSlice: MermaidTextSlice
    let side: DashboardMermaidArchitectureSide
    let groupSpan: DashboardMermaidSpan?
}

extension MermaidArchitectureParser {
    mutating func parseEdge(stmtStart: Int, cursor: inout ArchLineCursor) throws {
        let lhs = try parseLeftEdgeEndpoint(stmtStart: stmtStart, cursor: &cursor)
        cursor.skipSpace()
        let lhsArrow = consumeArrowHead(cursor: &cursor)
        let (label, labelMarkdown) = try readEdgeConnector(cursor: &cursor)
        cursor.skipSpace()
        let rhsArrow = consumeArrowHead(cursor: &cursor)
        let rhs = try parseRightEdgeEndpoint(cursor: &cursor)
        try ensureEndOfLine(cursor: &cursor, context: "architecture edge")

        try validateEdgeEndpoint(lhs)
        try validateEdgeEndpoint(rhs)

        let stmtSpan = prep.index.span(startOffset: stmtStart, endOffset: cursor.end)
        if edges.count + 1 > limits.maxEdges {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyEdges,
                message: "architecture diagram exceeds maximum edge count",
                span: stmtSpan
            )
        }
        let selector = "\(lhs.idSlice.text):\(lhs.side.rawValue)--\(rhs.side.rawValue):\(rhs.idSlice.text)"
        try targets.addSelectable(id: selector, kind: .connection, span: stmtSpan)
        edges.append(
            DashboardMermaidArchitectureEdge(
                selector: selector,
                leftID: lhs.idSlice.text,
                leftSide: lhs.side,
                leftArrow: lhsArrow,
                leftGroup: lhs.groupSpan != nil,
                rightID: rhs.idSlice.text,
                rightSide: rhs.side,
                rightArrow: rhsArrow,
                rightGroup: rhs.groupSpan != nil,
                label: label,
                labelMarkdown: labelMarkdown,
                span: stmtSpan
            )
        )
    }

    private func parseLeftEdgeEndpoint(
        stmtStart: Int,
        cursor: inout ArchLineCursor
    ) throws -> ArchitectureParsedEnd {
        let idSlice = try cursor.readID()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected architecture statement",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: sliceScalars(cursor.scalars, stmtStart, cursor.end)
            )
        }
        let groupSpan = try tryReadGroupModifier(cursor: &cursor)
        cursor.skipSpace()
        guard cursor.peek() == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' and port after architecture endpoint \"\(idSlice.text)\"",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: sliceScalars(cursor.scalars, stmtStart, cursor.end)
            )
        }
        cursor.offset += 1
        cursor.skipSpace()
        let side = try readSide(cursor: &cursor)
        return ArchitectureParsedEnd(idSlice: idSlice, side: side, groupSpan: groupSpan)
    }

    private func parseRightEdgeEndpoint(cursor: inout ArchLineCursor) throws -> ArchitectureParsedEnd {
        let side = try readSide(cursor: &cursor)
        cursor.skipSpace()
        guard cursor.peek() == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' before right-hand architecture endpoint",
                span: prep.index.span(startOffset: cursor.offset, endOffset: min(cursor.offset + 1, cursor.end))
            )
        }
        cursor.offset += 1
        cursor.skipSpace()
        let idSlice = try cursor.readID()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected right-hand architecture endpoint identifier",
                span: prep.index.span(startOffset: cursor.offset, endOffset: cursor.end)
            )
        }
        let groupSpan = try tryReadGroupModifier(cursor: &cursor)
        return ArchitectureParsedEnd(idSlice: idSlice, side: side, groupSpan: groupSpan)
    }

    private func consumeArrowHead(cursor: inout ArchLineCursor) -> Bool {
        if let ch = cursor.peek(), ch == "<" || ch == ">" {
            cursor.offset += 1
            cursor.skipSpace()
            return true
        }
        return false
    }

    private func readEdgeConnector(cursor: inout ArchLineCursor) throws -> (String, Bool) {
        if hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: "--") {
            cursor.offset += 2
            cursor.skipSpace()
            guard cursor.peek() == "[", let parsed = try cursor.tryReadBracketLabel() else { return ("", false) }
            cursor.skipSpace()
            if hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: "--") {
                cursor.offset += 2
            } else if cursor.peek() == "-" {
                cursor.offset += 1
            } else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected closing '--' after architecture edge label",
                    span: prep.index.span(startOffset: cursor.offset, endOffset: min(cursor.offset + 1, cursor.end))
                )
            }
            return parsed
        }
        if cursor.peek() == "-" {
            cursor.offset += 1
            cursor.skipSpace()
            guard cursor.peek() == "[", let parsed = try cursor.tryReadBracketLabel() else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected '--' or '-[label]-' in architecture edge",
                    span: prep.index.span(startOffset: cursor.offset - 1, endOffset: cursor.offset),
                    token: "-"
                )
            }
            cursor.skipSpace()
            guard cursor.peek() == "-" else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected closing '-' after architecture edge label",
                    span: prep.index.span(startOffset: cursor.offset, endOffset: min(cursor.offset + 1, cursor.end))
                )
            }
            cursor.offset += 1
            return parsed
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected '--' connector in architecture edge",
            span: prep.index.span(startOffset: cursor.offset, endOffset: min(cursor.offset + 1, cursor.end)),
            token: sliceScalars(cursor.scalars, cursor.offset, min(cursor.offset + 1, cursor.end))
        )
    }

    private func tryReadGroupModifier(cursor: inout ArchLineCursor) throws -> DashboardMermaidSpan? {
        guard cursor.peek() == "{" else { return nil }
        let start = cursor.offset
        if hasScalarPrefix(cursor.scalars, at: start, prefix: "{group}") {
            cursor.offset += 7
            return prep.index.span(startOffset: start, endOffset: cursor.offset)
        }
        var end = start + 1
        while end < cursor.end, cursor.scalars[end] != "}" { end += 1 }
        if end < cursor.end, cursor.scalars[end] == "}" { end += 1 }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected '{group}' modifier in architecture edge",
            span: prep.index.span(startOffset: start, endOffset: end),
            token: sliceScalars(cursor.scalars, start, end)
        )
    }

    private func readSide(cursor: inout ArchLineCursor) throws -> DashboardMermaidArchitectureSide {
        guard !cursor.isEOF else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidPort,
                message: "missing architecture port (expected L, R, T, or B)",
                span: prep.index.span(startOffset: cursor.offset, endOffset: cursor.offset)
            )
        }
        let start = cursor.offset
        while cursor.offset < cursor.end, isASCIIAlphaNum(cursor.scalars[cursor.offset]) { cursor.offset += 1 }
        if cursor.offset == start {
            let end = min(start + 1, cursor.end)
            throw DashboardMermaidDiagnostic(
                kind: .invalidPort,
                message: "invalid architecture port (expected L, R, T, or B)",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: sliceScalars(cursor.scalars, start, end)
            )
        }
        let token = sliceScalars(cursor.scalars, start, cursor.offset)
        guard let side = DashboardMermaidArchitectureSide(rawValue: token) else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidPort,
                message: "invalid architecture port \"\(token)\" (expected L, R, T, or B)",
                span: prep.index.span(startOffset: start, endOffset: cursor.offset),
                token: token
            )
        }
        return side
    }

    private func validateEdgeEndpoint(_ endpoint: ArchitectureParsedEnd) throws {
        let id = endpoint.idSlice.text
        guard let info = declared[id], info.kind == .service || info.kind == .junction else {
            throw DashboardMermaidDiagnostic(
                kind: .unknownReference,
                message: "undeclared architecture edge endpoint \"\(id)\"",
                span: prep.index.span(startOffset: endpoint.idSlice.start, endOffset: endpoint.idSlice.end),
                token: id
            )
        }
        if let groupSpan = endpoint.groupSpan, info.parentID.isEmpty {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "'{group}' modifier requires \"\(id)\" to belong to a group",
                span: groupSpan,
                token: "{group}"
            )
        }
    }
}
