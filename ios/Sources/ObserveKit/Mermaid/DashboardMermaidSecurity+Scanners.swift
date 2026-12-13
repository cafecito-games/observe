// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidSecurity {
    static func scanIdentifierSecurity(
        _ identifier: String,
        baseOffset: Int,
        index: MermaidSourceIndex
    ) throws {
        let scalars = Array(identifier.unicodeScalars)
        for cursor in 0..<scalars.count {
            try checkIdentifierSecurityAt(scalars: scalars, cursor: cursor, baseOffset: baseOffset, index: index)
        }
    }

    private static func checkIdentifierSecurityAt(
        scalars: [Unicode.Scalar],
        cursor: Int,
        baseOffset: Int,
        index: MermaidSourceIndex
    ) throws {
        if scalars[cursor] == "<" {
            if hasScalarPrefix(scalars, at: cursor, prefix: "<!--") {
                let end = findTagEnd(scalars: scalars, start: cursor)
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenHTML,
                    message: "HTML comments are not allowed",
                    span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + end),
                    token: sliceScalars(scalars, cursor, end)
                )
            }
            var tagStart = cursor + 1
            if tagStart < scalars.count, scalars[tagStart] == "/" { tagStart += 1 }
            if tagStart < scalars.count, isASCIILetter(scalars[tagStart]) {
                let end = findTagEnd(scalars: scalars, start: cursor)
                let token = sliceScalars(scalars, cursor, end)
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenHTML,
                    message: "HTML tag \"\(token)\" is not allowed",
                    span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + end),
                    token: token
                )
            }
        }
        if let externalEnd = matchExternalURL(scalars: scalars, cursor: cursor) {
            let token = sliceScalars(scalars, cursor, externalEnd)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenExternalResource,
                message: "external URL \"\(token)\" is not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + externalEnd),
                token: token
            )
        }
        if let dangerEnd = matchIdentifierDangerousURI(scalars: scalars, cursor: cursor) {
            let token = sliceScalars(scalars, cursor, dangerEnd)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "dangerous URI scheme \"\(token)\" is not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + dangerEnd),
                token: token
            )
        }
        if let handlerEnd = matchEventHandler(scalars: scalars, cursor: cursor) {
            let token = sliceScalars(scalars, cursor, handlerEnd)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML event handler \"\(token)\" is not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + handlerEnd),
                token: token
            )
        }
    }

    static func inspectAngleBracket(
        scalars: [Unicode.Scalar],
        cursor: Int,
        baseOffset: Int,
        index: MermaidSourceIndex
    ) throws -> Int? {
        try rejectHTMLCommentOrDecl(scalars: scalars, cursor: cursor, baseOffset: baseOffset, index: index)
        var tagStart = cursor + 1
        var isClosing = false
        if tagStart < scalars.count, scalars[tagStart] == "/" {
            isClosing = true
            tagStart += 1
        }
        guard tagStart < scalars.count, isASCIILetter(scalars[tagStart]) else { return nil }
        var nameEnd = tagStart
        while nameEnd < scalars.count, isHTMLTagNameChar(scalars[nameEnd]) { nameEnd += 1 }
        let tagNameLower = sliceScalars(scalars, tagStart, nameEnd).lowercased()

        if let closeIndex = findClosingAngle(scalars: scalars, from: nameEnd) {
            if !isClosing, tagNameLower == "br", isAllowedBRSuffix(scalars, from: nameEnd, to: closeIndex) {
                return closeIndex + 1
            }
            let token = sliceScalars(scalars, cursor, closeIndex + 1)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML tag \"\(token)\" is not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + closeIndex + 1),
                token: token
            )
        }
        let hasAttrBoundary =
            nameEnd == scalars.count || isSpaceOrTab(scalars[nameEnd])
            || scalars[nameEnd] == "/" || scalars[nameEnd] == "="
        if isUnclosedDangerousHTMLTag(tagNameLower), hasAttrBoundary {
            let token = sliceScalars(scalars, cursor, nameEnd)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML tag \"\(token)\" is not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + nameEnd),
                token: token
            )
        }
        return nil
    }

    private static func rejectHTMLCommentOrDecl(
        scalars: [Unicode.Scalar],
        cursor: Int,
        baseOffset: Int,
        index: MermaidSourceIndex
    ) throws {
        if hasScalarPrefix(scalars, at: cursor, prefix: "<!--") {
            var end = cursor + 4
            while end + 2 < scalars.count {
                if scalars[end] == "-", scalars[end + 1] == "-", scalars[end + 2] == ">" {
                    end += 3
                    break
                }
                end += 1
            }
            end = min(end, scalars.count)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML comments are not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + end),
                token: sliceScalars(scalars, cursor, end)
            )
        }
        if cursor + 2 < scalars.count, scalars[cursor + 1] == "!", isASCIILetter(scalars[cursor + 2]) {
            let end = findTagEnd(scalars: scalars, start: cursor)
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenHTML,
                message: "HTML declarations are not allowed",
                span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + end),
                token: sliceScalars(scalars, cursor, end)
            )
        }
    }

    private static func findClosingAngle(scalars: [Unicode.Scalar], from start: Int) -> Int? {
        var scan = start
        while scan < scalars.count {
            if scalars[scan] == ">" { return scan }
            if scalars[scan] == "<" { return nil }
            scan += 1
        }
        return nil
    }

    static func isForbiddenControlChar(_ scalar: Unicode.Scalar) -> Bool {
        let value = scalar.value
        if value < 0x20 { return value != 0x09 && value != 0x0A && value != 0x0D }
        if value == 0x7F { return true }
        return value >= 0x80 && value <= 0x9F
    }

    static func isAllowedBRSuffix(_ scalars: [Unicode.Scalar], from start: Int, to end: Int) -> Bool {
        var cursor = start
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        if cursor < end, scalars[cursor] == "/" { cursor += 1 }
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        return cursor == end
    }

    static func findTagEnd(scalars: [Unicode.Scalar], start: Int) -> Int {
        var scan = start + 1
        while scan < scalars.count {
            if scalars[scan] == ">" { return scan + 1 }
            if scalars[scan] == "<" { return scan }
            scan += 1
        }
        return scalars.count
    }

    static func matchExternalURL(scalars: [Unicode.Scalar], cursor: Int) -> Int? {
        if cursor > 0, isASCIIWordChar(scalars[cursor - 1]) { return nil }
        for prefix in ["http://", "https://", "file://"]
        where hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: prefix) {
            var end = cursor + prefix.count
            while end < scalars.count, !isURLTerminator(scalars[end]) { end += 1 }
            return end
        }
        return nil
    }

    static func matchIdentifierDangerousURI(scalars: [Unicode.Scalar], cursor: Int) -> Int? {
        if cursor > 0, isASCIIWordChar(scalars[cursor - 1]) { return nil }
        for prefix in ["javascript:", "vbscript:", "data:"]
        where hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: prefix) {
            var end = cursor + prefix.count
            while end < scalars.count, !isURLTerminator(scalars[end]) { end += 1 }
            return end
        }
        return nil
    }

    static func matchDangerousURI(scalars: [Unicode.Scalar], cursor: Int) -> Int? {
        if cursor > 0, isASCIIWordChar(scalars[cursor - 1]) { return nil }
        for prefix in ["javascript:", "vbscript:"] where hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: prefix) {
            var end = cursor + prefix.count
            while end < scalars.count, !isURLTerminator(scalars[end]) { end += 1 }
            return end
        }
        if hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "data:") {
            let afterColon = cursor + 5
            if looksLikeDataURI(scalars: scalars, start: afterColon) {
                var end = afterColon
                while end < scalars.count, !isURLTerminator(scalars[end]) { end += 1 }
                return end
            }
        }
        return nil
    }

    private static func looksLikeDataURI(scalars: [Unicode.Scalar], start: Int) -> Bool {
        guard start < scalars.count else { return false }
        if scalars[start] == "," || scalars[start] == ";" { return true }
        for mime in ["text/", "image/", "application/", "audio/", "video/"]
        where hasASCIIFoldPrefix(scalars, at: start, lowerPrefix: mime) {
            return true
        }
        return false
    }

    static func matchEventHandler(scalars: [Unicode.Scalar], cursor: Int) -> Int? {
        if cursor > 0, isASCIIWordChar(scalars[cursor - 1]) { return nil }
        guard hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "on") else { return nil }
        var scan = cursor + 2
        while scan < scalars.count, isASCIILetter(scalars[scan]) { scan += 1 }
        guard scan - cursor >= 4 else { return nil }
        var afterName = scan
        while afterName < scalars.count, isSpaceOrTab(scalars[afterName]) { afterName += 1 }
        if afterName < scalars.count, scalars[afterName] == "=" { return afterName + 1 }
        return nil
    }

    static func matchCSSURL(scalars: [Unicode.Scalar], cursor: Int) -> Int? {
        if cursor > 0, isASCIIWordChar(scalars[cursor - 1]) || scalars[cursor - 1] == "-" { return nil }
        guard hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "url") else { return nil }
        var scan = cursor + 3
        while scan < scalars.count, isSpaceOrTab(scalars[scan]) { scan += 1 }
        guard scan < scalars.count, scalars[scan] == "(" else { return nil }
        var end = scan + 1
        while end < scalars.count, scalars[end] != ")" { end += 1 }
        if end < scalars.count, scalars[end] == ")" { end += 1 }
        return end
    }

    private static func isUnclosedDangerousHTMLTag(_ nameLower: String) -> Bool {
        switch nameLower {
        case "script", "iframe", "img", "svg", "style", "object", "embed",
            "form", "input", "link", "meta", "base", "a", "div", "span":
            return true
        default:
            return false
        }
    }

    static func isURLTerminator(_ scalar: Unicode.Scalar) -> Bool {
        switch scalar {
        case " ", "\t", "\n", "\r", "\"", "'", ")", "]", ">", ";", ",":
            return true
        default:
            return false
        }
    }
}

// MARK: - Shared Scalar Helpers

internal func sliceScalars(_ scalars: [Unicode.Scalar], _ start: Int, _ end: Int) -> String {
    guard start < end else { return "" }
    var view = String.UnicodeScalarView()
    view.reserveCapacity(end - start)
    for idx in start..<end { view.append(scalars[idx]) }
    return String(view)
}

internal func hasScalarPrefix(_ scalars: [Unicode.Scalar], at offset: Int, prefix: String) -> Bool {
    let prefixScalars = Array(prefix.unicodeScalars)
    guard offset + prefixScalars.count <= scalars.count else { return false }
    for idx in 0..<prefixScalars.count where scalars[offset + idx] != prefixScalars[idx] { return false }
    return true
}

internal func hasASCIIFoldPrefix(_ scalars: [Unicode.Scalar], at offset: Int, lowerPrefix: String) -> Bool {
    let prefixScalars = Array(lowerPrefix.unicodeScalars)
    guard offset + prefixScalars.count <= scalars.count else { return false }
    for idx in 0..<prefixScalars.count where asciiLower(scalars[offset + idx]) != prefixScalars[idx] { return false }
    return true
}

internal func asciiLower(_ scalar: Unicode.Scalar) -> Unicode.Scalar {
    (scalar.value >= 0x41 && scalar.value <= 0x5A) ? (Unicode.Scalar(scalar.value + 32) ?? scalar) : scalar
}

internal func isASCIILetter(_ scalar: Unicode.Scalar) -> Bool {
    (scalar.value >= 0x61 && scalar.value <= 0x7A) || (scalar.value >= 0x41 && scalar.value <= 0x5A)
}

internal func isASCIIDigit(_ scalar: Unicode.Scalar) -> Bool {
    scalar.value >= 0x30 && scalar.value <= 0x39
}

internal func isASCIIAlphaNum(_ scalar: Unicode.Scalar) -> Bool {
    isASCIILetter(scalar) || isASCIIDigit(scalar)
}

internal func isASCIIWordChar(_ scalar: Unicode.Scalar) -> Bool {
    isASCIIAlphaNum(scalar) || scalar == "_"
}

internal func isHTMLTagNameChar(_ scalar: Unicode.Scalar) -> Bool {
    isASCIIAlphaNum(scalar) || scalar == "-" || scalar == ":"
}

internal func isSpaceOrTab(_ scalar: Unicode.Scalar) -> Bool {
    scalar == " " || scalar == "\t"
}

internal func trimScalarBounds(_ scalars: [Unicode.Scalar], start: Int, end: Int) -> (Int, Int) {
    var trimmedStart = start
    var trimmedEnd = end
    while trimmedStart < trimmedEnd, isSpaceOrTab(scalars[trimmedStart]) { trimmedStart += 1 }
    while trimmedEnd > trimmedStart, isSpaceOrTab(scalars[trimmedEnd - 1]) { trimmedEnd -= 1 }
    return (trimmedStart, trimmedEnd)
}

internal func isAccKeywordFollow(_ scalars: [Unicode.Scalar], at offset: Int) -> Bool {
    var scan = offset
    while scan < scalars.count, isSpaceOrTab(scalars[scan]) { scan += 1 }
    guard scan < scalars.count else { return false }
    return scalars[scan] == ":" || scalars[scan] == "{"
}

internal struct MermaidScalarToken: Sendable {
    let text: String
    let start: Int
    let end: Int
}

internal func splitSpaceTabSpans(
    _ scalars: [Unicode.Scalar],
    start: Int,
    end: Int
) -> [MermaidScalarToken] {
    var tokens: [MermaidScalarToken] = []
    var cursor = start
    while cursor < end {
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        if cursor >= end { break }
        let tokenStart = cursor
        while cursor < end, !isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        tokens.append(
            MermaidScalarToken(
                text: sliceScalars(scalars, tokenStart, cursor),
                start: tokenStart,
                end: cursor
            )
        )
    }
    return tokens
}

internal func splitStyleList(_ raw: String) -> [String] {
    raw.split(separator: ",").compactMap { segment in
        let trimmed = segment.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}
