// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidSequenceParser {
    mutating func parseAccTitle(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var cursor = start + 8
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        guard cursor < end, scalars[cursor] == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' after accTitle",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "accTitle"
            )
        }
        cursor += 1
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        accTitle = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, cursor, end),
            baseOffset: cursor,
            index: prep.index,
            limits: limits
        )
    }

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

    mutating func parseTitle(wordEnd: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var cursor = wordEnd
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        if cursor < end, scalars[cursor] == ":" {
            cursor += 1
            while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        }
        title = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, cursor, end),
            baseOffset: cursor,
            index: prep.index,
            limits: limits
        )
    }

    mutating func parseBoxOpen(stmtStart: Int, afterKeyword: Int, end: Int) throws {
        if blockStack.count + 1 > limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "sequence block nesting exceeds maximum depth",
                span: prep.index.span(startOffset: stmtStart, endOffset: afterKeyword),
                token: "box"
            )
        }
        let (argStart, argEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let (color, rawLabel) = Self.splitBoxColorAndLabel(prep.index.slice(argStart, argEnd))
        if !color.isEmpty {
            try MermaidSecurity.validateStylePayload(color, baseOffset: argStart, index: prep.index, limits: limits)
        }
        let label =
            rawLabel.isEmpty
            ? ""
            : try MermaidSecurity.validateAndNormalizeText(
                rawLabel,
                baseOffset: argStart,
                index: prep.index,
                limits: limits
            )
        let boxSpan = prep.index.span(startOffset: stmtStart, endOffset: end)
        boxes.append(MutableBox(label: label, color: color, participantIDs: [], span: boxSpan))
        blockStack.append(.box(openSpan: boxSpan, boxIndex: boxes.count - 1))
    }

    mutating func parseRectOpen(stmtStart: Int, afterKeyword: Int, end: Int) throws {
        if blockStack.count + 1 > limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "sequence block nesting exceeds maximum depth",
                span: prep.index.span(startOffset: stmtStart, endOffset: afterKeyword),
                token: "rect"
            )
        }
        let (colorStart, colorEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let color = prep.index.slice(colorStart, colorEnd)
        if !color.isEmpty {
            try MermaidSecurity.validateStylePayload(color, baseOffset: colorStart, index: prep.index, limits: limits)
        }
        blockStack.append(
            .rect(openSpan: prep.index.span(startOffset: stmtStart, endOffset: end), color: color, statements: []))
    }

    mutating func parseFragmentOpen(kind: String, stmtStart: Int, afterKeyword: Int, end: Int) throws {
        if blockStack.count + 1 > limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "sequence fragment nesting exceeds maximum depth",
                span: prep.index.span(startOffset: stmtStart, endOffset: afterKeyword),
                token: kind
            )
        }
        let (labelStart, labelEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            prep.index.slice(labelStart, labelEnd),
            baseOffset: labelStart,
            index: prep.index,
            limits: limits
        )
        blockStack.append(
            .fragment(
                openSpan: prep.index.span(startOffset: stmtStart, endOffset: end),
                kind: kind,
                label: normalized,
                sections: [MutableFragmentSection(label: normalized, statements: [])]
            )
        )
    }

    mutating func parseFragmentBranch(
        branchKind: String,
        stmtStart: Int,
        afterKeyword: Int,
        end: Int
    ) throws {
        guard case .fragment(let openSpan, let kind, let label, var sections) = blockStack.last else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected \"\(branchKind)\" outside matching fragment block",
                span: prep.index.span(startOffset: stmtStart, endOffset: afterKeyword),
                token: branchKind
            )
        }
        let valid =
            (branchKind == "else" && kind == "alt")
            || (branchKind == "and" && (kind == "par" || kind == "par_over"))
            || (branchKind == "option" && kind == "critical")
        guard valid else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "\"\(branchKind)\" is not valid inside \"\(kind)\" fragment",
                span: prep.index.span(startOffset: stmtStart, endOffset: afterKeyword),
                token: branchKind
            )
        }
        let (labelStart, labelEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            prep.index.slice(labelStart, labelEnd),
            baseOffset: labelStart,
            index: prep.index,
            limits: limits
        )
        sections.append(MutableFragmentSection(label: normalized, statements: []))
        blockStack[blockStack.count - 1] = .fragment(openSpan: openSpan, kind: kind, label: label, sections: sections)
    }

    mutating func parseBlockEnd(stmtStart: Int, end: Int) throws {
        guard let popped = blockStack.popLast() else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected 'end' without matching block",
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                token: "end"
            )
        }
        switch popped {
        case .rect(let span, let color, let inner):
            appendStatement(.rect(DashboardMermaidSequenceRect(color: color, statements: inner, span: span)))
        case .fragment(let span, let kind, let label, let sections):
            appendStatement(
                .fragment(
                    DashboardMermaidSequenceFragment(
                        kind: kind,
                        label: label,
                        sections: sections.map {
                            DashboardMermaidSequenceFragmentSection(label: $0.label, statements: $0.statements)
                        },
                        span: span
                    )
                )
            )
        case .box:
            break
        }
    }
}
