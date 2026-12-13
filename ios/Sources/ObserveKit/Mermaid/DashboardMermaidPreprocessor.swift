// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct MermaidSourceLine: Sendable {
    let start: Int
    let end: Int
    let trimStart: Int
    let trimEnd: Int
    let isComment: Bool
    let isObserveID: Bool
    let observeValue: String
    let observeSpan: DashboardMermaidSpan
}

internal struct MermaidPreprocessedSource: Sendable {
    let index: MermaidSourceIndex
    let lines: [MermaidSourceLine]
    let headerLine: Int
    let contentStart: Int
}

internal struct MermaidDetectedHeader: Sendable {
    let syntax: DashboardMermaidSyntax
    let keyword: String
    let headerEnd: Int
}

internal enum MermaidPreprocessor {
    static func preprocess(
        _ source: String,
        limits: DashboardMermaidLimits
    ) throws -> MermaidPreprocessedSource {
        let index = try MermaidSecurity.validateRawSource(source, limits: limits)
        let scalars = index.scalars
        let contentStart = (!scalars.isEmpty && scalars[0].value == 0xFEFF) ? 1 : 0

        let lines = splitSourceLines(scalars: scalars, contentStart: contentStart, index: index)
        let headerLine = findHeaderLine(lines)
        let allowMultilineQuotes = !isSequenceHeaderLine(
            scalars: scalars,
            lines: lines,
            headerLine: headerLine
        )

        try scanForbiddenDirectives(
            scalars: scalars,
            start: contentStart,
            allowMultiline: allowMultilineQuotes,
            index: index
        )
        try scanForbiddenFrontmatter(
            scalars: scalars,
            lines: lines,
            allowMultiline: allowMultilineQuotes,
            index: index
        )

        return MermaidPreprocessedSource(
            index: index,
            lines: lines,
            headerLine: headerLine,
            contentStart: contentStart
        )
    }

    private static func findHeaderLine(_ lines: [MermaidSourceLine]) -> Int {
        for lineIndex in 0..<lines.count {
            let line = lines[lineIndex]
            if line.trimStart >= line.trimEnd || line.isComment { continue }
            return lineIndex
        }
        return -1
    }

    private static func isSequenceHeaderLine(
        scalars: [Unicode.Scalar],
        lines: [MermaidSourceLine],
        headerLine: Int
    ) -> Bool {
        guard headerLine >= 0, headerLine < lines.count else { return false }
        let line = lines[headerLine]
        let codeEnd = stripInlineComment(scalars: scalars, start: line.trimStart, end: line.trimEnd)
        var tokenEnd = line.trimStart
        while tokenEnd < codeEnd, isHeaderKeywordChar(scalars[tokenEnd]) { tokenEnd += 1 }
        return sliceScalars(scalars, line.trimStart, tokenEnd) == "sequenceDiagram"
    }

    static func detect(from prep: MermaidPreprocessedSource) throws -> MermaidDetectedHeader {
        guard prep.headerLine >= 0 else {
            throw DashboardMermaidDiagnostic(
                kind: .empty,
                message: "mermaid diagram source is empty",
                span: .noSpan
            )
        }

        let line = prep.lines[prep.headerLine]
        let scalars = prep.index.scalars
        var codeEnd = stripInlineComment(scalars: scalars, start: line.trimStart, end: line.trimEnd)
        while codeEnd > line.trimStart, isSpaceOrTab(scalars[codeEnd - 1]) { codeEnd -= 1 }

        try scanLineForRawHTMLOrExternal(scalars: scalars, start: line.trimStart, end: codeEnd, index: prep.index)

        let tokenStart = line.trimStart
        var tokenEnd = tokenStart
        while tokenEnd < codeEnd, isHeaderKeywordChar(scalars[tokenEnd]) { tokenEnd += 1 }
        if tokenEnd == tokenStart {
            var badEnd = tokenStart + 1
            while badEnd < codeEnd, !isSpaceOrTab(scalars[badEnd]), scalars[badEnd] != ";" { badEnd += 1 }
            let token = sliceScalars(scalars, tokenStart, badEnd)
            throw DashboardMermaidDiagnostic(
                kind: .unsupportedSyntax,
                message: "unsupported or missing mermaid diagram header \"\(token)\"",
                span: prep.index.span(startOffset: tokenStart, endOffset: badEnd),
                token: token
            )
        }

        let keyword = sliceScalars(scalars, tokenStart, tokenEnd)
        switch keyword {
        case "flowchart", "graph":
            return MermaidDetectedHeader(syntax: .flowchart, keyword: keyword, headerEnd: tokenEnd)
        case "architecture-beta", "architecture":
            return MermaidDetectedHeader(syntax: .architecture, keyword: keyword, headerEnd: tokenEnd)
        case "sequenceDiagram":
            return MermaidDetectedHeader(syntax: .sequence, keyword: keyword, headerEnd: tokenEnd)
        case "stateDiagram", "stateDiagram-v2":
            return MermaidDetectedHeader(syntax: .state, keyword: keyword, headerEnd: tokenEnd)
        default:
            throw DashboardMermaidDiagnostic(
                kind: .unsupportedSyntax,
                message: "unsupported mermaid diagram syntax \"\(keyword)\"",
                span: prep.index.span(startOffset: tokenStart, endOffset: tokenEnd),
                token: keyword
            )
        }
    }

    static func stripInlineComment(scalars: [Unicode.Scalar], start: Int, end: Int) -> Int {
        var inDouble = false
        var inSingle = false
        var cursor = start
        while cursor < end {
            let current = scalars[cursor]
            if inDouble {
                if current == "\\", cursor + 1 < end {
                    cursor += 2
                    continue
                }
                if current == "\"" { inDouble = false }
                cursor += 1
                continue
            }
            if inSingle {
                if current == "\\", cursor + 1 < end {
                    cursor += 2
                    continue
                }
                if current == "'" { inSingle = false }
                cursor += 1
                continue
            }
            if current == "\"" {
                inDouble = true
            } else if current == "'" {
                inSingle = true
            } else if current == "%", cursor + 1 < end, scalars[cursor + 1] == "%" {
                return cursor
            }
            cursor += 1
        }
        return end
    }

    static func checkNoObserveIDComments(_ prep: MermaidPreprocessedSource) throws {
        for line in prep.lines where line.isObserveID {
            throw DashboardMermaidDiagnostic(
                kind: .misplacedObserveID,
                message: "%% observe-id: annotations are only allowed immediately before sequence diagram messages",
                span: line.observeSpan,
                token: prep.index.slice(line.trimStart, line.trimEnd)
            )
        }
    }

    static func isValidObserveID(_ value: String) -> Bool {
        guard !value.isEmpty else { return false }
        for (idx, scalar) in value.unicodeScalars.enumerated() {
            if idx == 0 {
                if !isASCIILetter(scalar) && scalar != "_" { return false }
            } else if !isASCIIAlphaNum(scalar) && scalar != "_" && scalar != "." && scalar != "-" {
                return false
            }
        }
        return true
    }

    private static func isHeaderKeywordChar(_ scalar: Unicode.Scalar) -> Bool {
        isASCIIAlphaNum(scalar) || scalar == "-" || scalar == "_"
    }
}
