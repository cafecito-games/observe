// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal enum MermaidSecurity {
    static func validateRawSource(
        _ source: String,
        limits: DashboardMermaidLimits
    ) throws -> MermaidSourceIndex {
        // Enforce byte limit before scanning Unicode scalars.
        if source.utf8.count > limits.maxSourceBytes {
            throw DashboardMermaidDiagnostic(
                kind: .sourceTooLarge,
                message: "mermaid source exceeds maximum byte length",
                span: .noSpan
            )
        }

        let scalars = Array(source.unicodeScalars)
        let index = MermaidSourceIndex(scalars: scalars)
        try scanControlCharsAndLineLimit(scalars: scalars, index: index, limits: limits)
        return index
    }

    private static func scanControlCharsAndLineLimit(
        scalars: [Unicode.Scalar],
        index: MermaidSourceIndex,
        limits: DashboardMermaidLimits
    ) throws {
        var lineNumber = 1
        var offset = 0
        while offset < scalars.count {
            let current = scalars[offset]
            if isForbiddenControlChar(current) {
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenControlChar,
                    message: "mermaid source contains a forbidden control character",
                    span: index.span(startOffset: offset, endOffset: offset + 1),
                    token: String(current)
                )
            }
            if current == "\r" || current == "\n" {
                var nextOffset = offset + 1
                if current == "\r", nextOffset < scalars.count, scalars[nextOffset] == "\n" {
                    nextOffset += 1
                    offset += 1
                }
                if nextOffset < scalars.count {
                    lineNumber += 1
                    if lineNumber > limits.maxLines {
                        throw DashboardMermaidDiagnostic(
                            kind: .tooManyLines,
                            message: "mermaid source exceeds maximum line count",
                            span: index.span(startOffset: nextOffset, endOffset: min(nextOffset + 1, scalars.count))
                        )
                    }
                }
            }
            offset += 1
        }
    }

    static func validateIdentifier(
        _ identifier: String,
        span: DashboardMermaidSpan,
        limits: DashboardMermaidLimits,
        index: MermaidSourceIndex
    ) throws {
        if identifier.utf8.count > limits.maxIdentifierBytes {
            throw DashboardMermaidDiagnostic(
                kind: .identifierTooLong,
                message: "identifier exceeds maximum byte length",
                span: span,
                token: identifier
            )
        }
        try scanIdentifierSecurity(identifier, baseOffset: span.startOffset, index: index)
    }

    static func validateAndNormalizeText(
        _ text: String,
        baseOffset: Int,
        index: MermaidSourceIndex,
        limits: DashboardMermaidLimits
    ) throws -> String {
        let scalars = Array(text.unicodeScalars)
        var normalized = String.UnicodeScalarView()
        normalized.reserveCapacity(scalars.count)

        var cursor = 0
        while cursor < scalars.count {
            if let advanceTo = try checkTextSecurityAt(
                scalars: scalars,
                cursor: cursor,
                baseOffset: baseOffset,
                index: index
            ) {
                normalized.append("\n")
                cursor = advanceTo
                continue
            }
            normalized.append(scalars[cursor])
            cursor += 1
        }

        let result = String(normalized)
        if result.utf8.count > limits.maxLabelBytes {
            throw DashboardMermaidDiagnostic(
                kind: .labelTooLong,
                message: "label exceeds maximum byte length",
                span: index.span(startOffset: baseOffset, endOffset: baseOffset + scalars.count)
            )
        }
        return result
    }

    private static func checkTextSecurityAt(
        scalars: [Unicode.Scalar],
        cursor: Int,
        baseOffset: Int,
        index: MermaidSourceIndex
    ) throws -> Int? {
        if scalars[cursor] == "<" {
            if let advanceTo = try inspectAngleBracket(
                scalars: scalars,
                cursor: cursor,
                baseOffset: baseOffset,
                index: index
            ) {
                return advanceTo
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
        if let dangerEnd = matchDangerousURI(scalars: scalars, cursor: cursor) {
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
        return nil
    }

    static func validateStylePayload(
        _ text: String,
        baseOffset: Int,
        index: MermaidSourceIndex,
        limits: DashboardMermaidLimits
    ) throws {
        let scalars = Array(text.unicodeScalars)
        for cursor in 0..<scalars.count {
            if let urlEnd = matchCSSURL(scalars: scalars, cursor: cursor) {
                let token = sliceScalars(scalars, cursor, urlEnd)
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenExternalResource,
                    message: "CSS url() is not allowed in diagram styles",
                    span: index.span(startOffset: baseOffset + cursor, endOffset: baseOffset + urlEnd),
                    token: token
                )
            }
        }
        _ = try validateAndNormalizeText(text, baseOffset: baseOffset, index: index, limits: limits)
    }

    static func validateArchitectureIcon(
        _ icon: String,
        span: DashboardMermaidSpan,
        limits: DashboardMermaidLimits,
        index: MermaidSourceIndex
    ) throws {
        try validateIdentifier(icon, span: span, limits: limits, index: index)
        if icon.contains("://") || icon.contains("/") || icon.contains("\\") || icon.contains("..") {
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenExternalResource,
                message: "external URL or path icon \"\(icon)\" is not allowed",
                span: span,
                token: icon
            )
        }
        if icon.isEmpty {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "architecture icon name cannot be empty",
                span: span,
                token: icon
            )
        }
        for segment in icon.split(separator: ":", omittingEmptySubsequences: false) {
            if segment.isEmpty {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "invalid architecture icon name \"\(icon)\"",
                    span: span,
                    token: icon
                )
            }
            for scalar in segment.unicodeScalars where !isASCIIAlphaNum(scalar) && scalar != "_" && scalar != "-" {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "invalid architecture icon name \"\(icon)\"",
                    span: span,
                    token: icon
                )
            }
        }
    }
}

internal func trimUnicodeSpaceBounds(_ scalars: [Unicode.Scalar], start: Int, end: Int) -> (Int, Int) {
    var trimmedStart = start
    var trimmedEnd = end
    while trimmedStart < trimmedEnd, scalars[trimmedStart].properties.isWhitespace { trimmedStart += 1 }
    while trimmedEnd > trimmedStart, scalars[trimmedEnd - 1].properties.isWhitespace { trimmedEnd -= 1 }
    return (trimmedStart, trimmedEnd)
}

internal func indexSpaceOrTab(_ scalars: [Unicode.Scalar], start: Int, end: Int) -> Int? {
    for cursor in start..<end where isSpaceOrTab(scalars[cursor]) { return cursor }
    return nil
}
