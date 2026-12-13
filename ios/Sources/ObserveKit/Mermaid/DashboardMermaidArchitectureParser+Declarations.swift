// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidArchitectureParser {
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

    mutating func parseAccTitle(start: Int, end: Int, cursor: inout ArchLineCursor) throws {
        cursor.offset += 8
        cursor.skipSpace()
        guard cursor.peek() == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' after accTitle",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "accTitle"
            )
        }
        cursor.offset += 1
        cursor.skipSpace()
        let raw = sliceScalars(cursor.scalars, cursor.offset, end).trimmingCharacters(in: .whitespaces)
        accTitle = try MermaidSecurity.validateAndNormalizeText(
            raw,
            baseOffset: cursor.offset,
            index: prep.index,
            limits: limits
        )
    }

    mutating func parseTitle(end: Int, cursor: inout ArchLineCursor) throws {
        cursor.offset += 5
        cursor.skipSpace()
        if cursor.peek() == ":" {
            cursor.offset += 1
            cursor.skipSpace()
        }
        let raw = sliceScalars(cursor.scalars, cursor.offset, end).trimmingCharacters(in: .whitespaces)
        title = try MermaidSecurity.validateAndNormalizeText(
            raw,
            baseOffset: cursor.offset,
            index: prep.index,
            limits: limits
        )
    }

    mutating func parseGroup(stmtStart: Int, cursor: inout ArchLineCursor) throws {
        let idSlice = try cursor.readID()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected group identifier",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: "group"
            )
        }
        cursor.skipSpace()
        let icon = try cursor.tryReadIcon() ?? ""
        cursor.skipSpace()
        let labelInfo = try cursor.tryReadBracketLabel()
        let (parentID, parentDepth) = try parseOptionalParent(cursor: &cursor)
        try ensureEndOfLine(cursor: &cursor, context: "group declaration")

        let stmtSpan = prep.index.span(startOffset: stmtStart, endOffset: cursor.end)
        let depth = parentDepth + 1
        if depth > limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "architecture group nesting exceeds maximum depth",
                span: stmtSpan,
                token: idSlice.text
            )
        }
        try checkDuplicateAndNodeCap(
            id: idSlice.text,
            idSpan: prep.index.span(startOffset: idSlice.start, endOffset: idSlice.end),
            stmtSpan: stmtSpan
        )
        try targets.addUnique(id: idSlice.text, kind: .group, span: stmtSpan)
        declared[idSlice.text] = DeclaredNode(kind: .group, parentID: parentID, depth: depth)
        groups.append(
            DashboardMermaidArchitectureGroup(
                id: idSlice.text,
                icon: icon,
                label: labelInfo?.text ?? "",
                labelMarkdown: labelInfo?.markdown ?? false,
                parentID: parentID,
                span: stmtSpan
            )
        )
    }

    mutating func parseService(stmtStart: Int, cursor: inout ArchLineCursor) throws {
        let idSlice = try cursor.readID()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected service identifier",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: "service"
            )
        }
        cursor.skipSpace()
        var icon = ""
        var iconText = ""
        if let quote = cursor.peek(), quote == "\"" || quote == "'" {
            iconText = try cursor.tryReadQuotedString()?.text ?? ""
        } else {
            icon = try cursor.tryReadIcon() ?? ""
        }
        cursor.skipSpace()
        let labelInfo = try cursor.tryReadBracketLabel()
        let (parentID, _) = try parseOptionalParent(cursor: &cursor)
        try ensureEndOfLine(cursor: &cursor, context: "service declaration")

        let stmtSpan = prep.index.span(startOffset: stmtStart, endOffset: cursor.end)
        try checkDuplicateAndNodeCap(
            id: idSlice.text,
            idSpan: prep.index.span(startOffset: idSlice.start, endOffset: idSlice.end),
            stmtSpan: stmtSpan
        )
        try targets.addUnique(id: idSlice.text, kind: .service, span: stmtSpan)
        declared[idSlice.text] = DeclaredNode(kind: .service, parentID: parentID, depth: 0)
        services.append(
            DashboardMermaidArchitectureService(
                id: idSlice.text,
                icon: icon,
                iconText: iconText,
                label: labelInfo?.text ?? "",
                labelMarkdown: labelInfo?.markdown ?? false,
                parentID: parentID,
                span: stmtSpan
            )
        )
    }

    mutating func parseJunction(stmtStart: Int, cursor: inout ArchLineCursor) throws {
        let idSlice = try cursor.readID()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected junction identifier",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: "junction"
            )
        }
        let (parentID, _) = try parseOptionalParent(cursor: &cursor)
        try ensureEndOfLine(cursor: &cursor, context: "junction declaration")

        let stmtSpan = prep.index.span(startOffset: stmtStart, endOffset: cursor.end)
        try checkDuplicateAndNodeCap(
            id: idSlice.text,
            idSpan: prep.index.span(startOffset: idSlice.start, endOffset: idSlice.end),
            stmtSpan: stmtSpan
        )
        declared[idSlice.text] = DeclaredNode(kind: .junction, parentID: parentID, depth: 0)
        junctions.append(DashboardMermaidArchitectureJunction(id: idSlice.text, parentID: parentID, span: stmtSpan))
    }

    mutating func parseAlignment(stmtStart: Int, cursor: inout ArchLineCursor) throws {
        let dirSlice = cursor.readWord()
        guard dirSlice.text == "row" || dirSlice.text == "column" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "align direction must be 'row' or 'column'",
                span: prep.index.span(startOffset: dirSlice.start, endOffset: max(dirSlice.end, dirSlice.start + 1)),
                token: dirSlice.text
            )
        }
        var members: [String] = []
        while true {
            cursor.skipSpace()
            if cursor.isEOF { break }
            let memberSlice = try cursor.readID()
            guard !memberSlice.text.isEmpty else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected member identifier in align statement",
                    span: prep.index.span(startOffset: cursor.offset, endOffset: cursor.end),
                    token: sliceScalars(cursor.scalars, cursor.offset, cursor.end)
                )
            }
            guard let info = declared[memberSlice.text], info.kind == .service || info.kind == .junction else {
                throw DashboardMermaidDiagnostic(
                    kind: .unknownReference,
                    message: "undeclared architecture alignment member \"\(memberSlice.text)\"",
                    span: prep.index.span(startOffset: memberSlice.start, endOffset: memberSlice.end),
                    token: memberSlice.text
                )
            }
            members.append(memberSlice.text)
        }
        guard members.count >= 2 else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "align statement requires at least two members",
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end),
                token: "align"
            )
        }
        alignments.append(
            DashboardMermaidArchitectureAlignment(
                direction: dirSlice.text,
                members: members,
                span: prep.index.span(startOffset: stmtStart, endOffset: cursor.end)
            )
        )
    }

    private func parseOptionalParent(cursor: inout ArchLineCursor) throws -> (parentID: String, depth: Int) {
        cursor.skipSpace()
        guard !cursor.isEOF else { return ("", 0) }
        let saved = cursor.offset
        let wordSlice = cursor.readWord()
        guard wordSlice.text == "in", wordSlice.end == cursor.end || isSpaceOrTab(cursor.scalars[wordSlice.end]) else {
            cursor.offset = saved
            return ("", 0)
        }
        cursor.skipSpace()
        let parentSlice = try cursor.readID()
        guard !parentSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected group ID after 'in'",
                span: prep.index.span(startOffset: saved, endOffset: cursor.end),
                token: "in"
            )
        }
        guard let info = declared[parentSlice.text], info.kind == .group else {
            throw DashboardMermaidDiagnostic(
                kind: .unknownReference,
                message: "undeclared architecture parent group \"\(parentSlice.text)\"",
                span: prep.index.span(startOffset: parentSlice.start, endOffset: parentSlice.end),
                token: parentSlice.text
            )
        }
        return (parentSlice.text, info.depth)
    }

    private func checkDuplicateAndNodeCap(
        id: String,
        idSpan: DashboardMermaidSpan,
        stmtSpan: DashboardMermaidSpan
    ) throws {
        if declared[id] != nil {
            throw DashboardMermaidDiagnostic(
                kind: .duplicateTargetID,
                message: "duplicate architecture identifier \"\(id)\"",
                span: idSpan,
                token: id
            )
        }
        if totalNodeCount + 1 > limits.maxNodes {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyNodes,
                message: "architecture diagram exceeds maximum node count",
                span: stmtSpan,
                token: id
            )
        }
    }

    func ensureEndOfLine(cursor: inout ArchLineCursor, context: String) throws {
        cursor.skipSpace()
        guard cursor.isEOF else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected trailing tokens on \(context)",
                span: prep.index.span(startOffset: cursor.offset, endOffset: cursor.end),
                token: sliceScalars(cursor.scalars, cursor.offset, cursor.end)
            )
        }
    }
}
