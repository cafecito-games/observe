// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidPreprocessor {
    static func scanLineForRawHTMLOrExternal(
        scalars: [Unicode.Scalar],
        start: Int,
        end: Int,
        index: MermaidSourceIndex
    ) throws {
        var cursor = start
        while cursor < end {
            if scalars[cursor] == "<" {
                if let skipCount = skippedMermaidAnglePrefix(scalars: scalars, cursor: cursor, end: end) {
                    cursor += skipCount
                    continue
                }
                try inspectRawLineHTMLTag(
                    scalars: scalars,
                    cursor: cursor,
                    end: end,
                    index: index,
                    advanceTo: &cursor
                )
            }
            if let externalEnd = MermaidSecurity.matchExternalURL(scalars: scalars, cursor: cursor) {
                let clampedEnd = min(externalEnd, end)
                let token = sliceScalars(scalars, cursor, clampedEnd)
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenExternalResource,
                    message: "external URL \"\(token)\" is not allowed",
                    span: index.span(startOffset: cursor, endOffset: clampedEnd),
                    token: token
                )
            }
            cursor += 1
        }
    }

    static func scanForbiddenDirectives(
        scalars: [Unicode.Scalar],
        start: Int,
        allowMultiline: Bool,
        index: MermaidSourceIndex
    ) throws {
        var cursor = start
        while cursor < scalars.count {
            if isQuotedStringOpener(scalars: scalars, at: cursor) {
                if let closeQuote = findBalancedDoubleQuoteEnd(
                    scalars: scalars,
                    openQuote: cursor,
                    allowMultiline: allowMultiline
                ) {
                    try scanDirectiveInsideQuote(
                        scalars: scalars,
                        from: cursor + 1,
                        to: closeQuote,
                        index: index
                    )
                    cursor = closeQuote + 1
                    continue
                }
            }
            if scalars[cursor] == "%", cursor + 1 < scalars.count, scalars[cursor + 1] == "%" {
                if cursor + 2 < scalars.count, scalars[cursor + 2] == "{" {
                    try throwDirectiveDiagnostic(scalars: scalars, start: cursor, index: index)
                }
                while cursor < scalars.count, scalars[cursor] != "\n", scalars[cursor] != "\r" {
                    cursor += 1
                }
                continue
            }
            cursor += 1
        }
    }

    static func splitSourceLines(
        scalars: [Unicode.Scalar],
        contentStart: Int,
        index: MermaidSourceIndex
    ) -> [MermaidSourceLine] {
        var lines: [MermaidSourceLine] = []
        var cursor = contentStart
        while cursor <= scalars.count {
            let lineStart = cursor
            while cursor < scalars.count, scalars[cursor] != "\n", scalars[cursor] != "\r" { cursor += 1 }
            let lineEnd = cursor
            lines.append(buildSourceLine(scalars: scalars, lineStart: lineStart, lineEnd: lineEnd, index: index))
            if cursor >= scalars.count { break }
            if scalars[cursor] == "\r", cursor + 1 < scalars.count, scalars[cursor + 1] == "\n" {
                cursor += 2
            } else {
                cursor += 1
            }
        }
        return lines
    }

    static func scanForbiddenFrontmatter(
        scalars: [Unicode.Scalar],
        lines: [MermaidSourceLine],
        allowMultiline: Bool,
        index: MermaidSourceIndex
    ) throws {
        var quoteEnd = -1
        for line in lines {
            if quoteEnd < line.start {
                let isDashFence =
                    line.trimEnd - line.trimStart == 3
                    && scalars[line.trimStart] == "-" && scalars[line.trimStart + 1] == "-"
                    && scalars[line.trimStart + 2] == "-"
                if isDashFence {
                    throw DashboardMermaidDiagnostic(
                        kind: .forbiddenFrontmatter,
                        message: "YAML frontmatter blocks are not allowed",
                        span: index.span(startOffset: line.trimStart, endOffset: line.trimEnd),
                        token: "---"
                    )
                }
            }
            if allowMultiline {
                quoteEnd = advanceFrontmatterQuoteEnd(scalars: scalars, line: line, quoteEnd: quoteEnd)
            }
        }
    }

    private static func advanceFrontmatterQuoteEnd(
        scalars: [Unicode.Scalar],
        line: MermaidSourceLine,
        quoteEnd: Int
    ) -> Int {
        var scanStart = line.start
        if quoteEnd >= scanStart {
            if quoteEnd >= line.end { return quoteEnd }
            scanStart = quoteEnd + 1
        }
        var cursor = scanStart
        while cursor < line.end {
            if scalars[cursor] == "%", cursor + 1 < line.end, scalars[cursor + 1] == "%" {
                break
            }
            if isQuotedStringOpener(scalars: scalars, at: cursor) {
                if let closeQuote = findBalancedDoubleQuoteEnd(
                    scalars: scalars,
                    openQuote: cursor,
                    allowMultiline: true
                ) {
                    if closeQuote >= line.end { return closeQuote }
                    cursor = closeQuote + 1
                    continue
                }
            }
            cursor += 1
        }
        return quoteEnd
    }

    private static func isQuotedStringOpener(scalars: [Unicode.Scalar], at offset: Int) -> Bool {
        scalars[offset] == "\"" && (offset == 0 || !isASCIIWordChar(scalars[offset - 1]))
    }

    private static func scanDirectiveInsideQuote(
        scalars: [Unicode.Scalar],
        from start: Int,
        to end: Int,
        index: MermaidSourceIndex
    ) throws {
        var inner = start
        while inner + 2 < end {
            if scalars[inner] == "%", scalars[inner + 1] == "%", scalars[inner + 2] == "{" {
                try throwDirectiveDiagnostic(scalars: scalars, start: inner, index: index)
            }
            inner += 1
        }
    }

    private static func findBalancedDoubleQuoteEnd(
        scalars: [Unicode.Scalar],
        openQuote: Int,
        allowMultiline: Bool
    ) -> Int? {
        guard openQuote < scalars.count, scalars[openQuote] == "\"" else { return nil }
        if openQuote + 1 < scalars.count, scalars[openQuote + 1] == "`" {
            return findBalancedMarkdownQuoteEnd(
                scalars: scalars,
                start: openQuote + 2,
                allowMultiline: allowMultiline
            )
        }
        var scan = openQuote + 1
        while scan < scalars.count {
            let current = scalars[scan]
            if !allowMultiline, current == "\n" || current == "\r" { return nil }
            if current == "\\", scan + 1 < scalars.count {
                let next = scalars[scan + 1]
                if !allowMultiline, next == "\n" || next == "\r" { return nil }
                scan += 2
                continue
            }
            if current == "\"" { return scan }
            scan += 1
        }
        return nil
    }

    private static func findBalancedMarkdownQuoteEnd(
        scalars: [Unicode.Scalar],
        start: Int,
        allowMultiline: Bool
    ) -> Int? {
        var scan = start
        while scan + 1 < scalars.count {
            if !allowMultiline, scalars[scan] == "\n" || scalars[scan] == "\r" { return nil }
            if scalars[scan] == "`", scalars[scan + 1] == "\"" { return scan + 1 }
            scan += 1
        }
        return nil
    }

    private static func buildSourceLine(
        scalars: [Unicode.Scalar],
        lineStart: Int,
        lineEnd: Int,
        index: MermaidSourceIndex
    ) -> MermaidSourceLine {
        let (trimStart, trimEnd) = trimScalarBounds(scalars, start: lineStart, end: lineEnd)
        var isComment = false
        var isObserveID = false
        var observeValue = ""
        var observeSpan = DashboardMermaidSpan.noSpan
        if trimEnd - trimStart >= 2, scalars[trimStart] == "%", scalars[trimStart + 1] == "%" {
            isComment = true
            let body = sliceScalars(scalars, trimStart + 2, trimEnd).trimmingCharacters(in: .whitespaces)
            if body.hasPrefix("observe-id:") {
                isObserveID = true
                observeValue = String(body.dropFirst("observe-id:".count)).trimmingCharacters(in: .whitespaces)
                observeSpan = index.span(startOffset: trimStart, endOffset: trimEnd)
            }
        }
        return MermaidSourceLine(
            start: lineStart,
            end: lineEnd,
            trimStart: trimStart,
            trimEnd: trimEnd,
            isComment: isComment,
            isObserveID: isObserveID,
            observeValue: observeValue,
            observeSpan: observeSpan
        )
    }

    private static func throwDirectiveDiagnostic(
        scalars: [Unicode.Scalar],
        start: Int,
        index: MermaidSourceIndex
    ) throws -> Never {
        var directiveEnd = start + 3
        var scan = start + 3
        while scan + 2 < scalars.count {
            if scalars[scan] == "}", scalars[scan + 1] == "%", scalars[scan + 2] == "%" {
                directiveEnd = scan + 3
                break
            }
            scan += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .forbiddenDirective,
            message: "mermaid %%{...}%% directives are not allowed",
            span: index.span(startOffset: start, endOffset: directiveEnd),
            token: sliceScalars(scalars, start, directiveEnd)
        )
    }

    private static func skippedMermaidAnglePrefix(
        scalars: [Unicode.Scalar],
        cursor: Int,
        end: Int
    ) -> Int? {
        for stereo in ["<<fork>>", "<<join>>", "<<choice>>"]
        where hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: stereo) {
            return stereo.count
        }
        if cursor + 1 < end, scalars[cursor + 1] == "-" { return 1 }
        if cursor + 2 < end, scalars[cursor + 1] == "<", scalars[cursor + 2] == "-" { return 2 }
        return nil
    }

    private static func inspectRawLineHTMLTag(
        scalars: [Unicode.Scalar],
        cursor: Int,
        end: Int,
        index: MermaidSourceIndex,
        advanceTo: inout Int
    ) throws {
        if hasScalarPrefix(scalars, at: cursor, prefix: "<!--") {
            let tagEnd = MermaidSecurity.findTagEnd(scalars: scalars, start: cursor)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML comments are not allowed",
                span: index.span(startOffset: cursor, endOffset: tagEnd),
                token: sliceScalars(scalars, cursor, tagEnd)
            )
        }
        var tagStart = cursor + 1
        var isClosing = false
        if tagStart < end, scalars[tagStart] == "/" {
            isClosing = true
            tagStart += 1
        }
        guard tagStart < end, isASCIILetter(scalars[tagStart]) else { return }
        var nameEnd = tagStart
        while nameEnd < end, isHTMLTagNameChar(scalars[nameEnd]) { nameEnd += 1 }
        let tagNameLower = sliceScalars(scalars, tagStart, nameEnd).lowercased()
        var closeIndex = -1
        for scan in nameEnd..<end {
            if scalars[scan] == ">" {
                closeIndex = scan
                break
            }
            if scalars[scan] == "<" { break }
        }
        guard closeIndex >= 0 else { return }
        if !isClosing, tagNameLower == "br", MermaidSecurity.isAllowedBRSuffix(scalars, from: nameEnd, to: closeIndex) {
            advanceTo = closeIndex
            return
        }
        let token = sliceScalars(scalars, cursor, closeIndex + 1)
        throw DashboardMermaidDiagnostic(
            kind: .forbiddenHTML,
            message: "HTML tag \"\(token)\" is not allowed",
            span: index.span(startOffset: cursor, endOffset: closeIndex + 1),
            token: token
        )
    }
}
