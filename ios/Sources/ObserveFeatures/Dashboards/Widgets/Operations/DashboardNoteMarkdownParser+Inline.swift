// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal enum NoteReferenceLinkTarget: Sendable, Hashable {
    case safe(URL)
    case unsafe
}

internal struct NoteInlineStepResult {
    let emittedInline: DashboardNoteInline?
    let plainAppend: String?
    let nextIndex: String.Index
}

extension DashboardNoteMarkdownParser {
    internal static func parseInlines(
        _ text: String,
        referenceLinks: [String: NoteReferenceLinkTarget] = [:]
    ) -> [DashboardNoteInline] {
        var result: [DashboardNoteInline] = []
        var plainBuffer = ""
        var index = text.startIndex

        while index < text.endIndex {
            if let step = parseSpecialInline(in: text, at: index, referenceLinks: referenceLinks) {
                if let inline = step.emittedInline {
                    flushPlainBuffer(&plainBuffer, into: &result)
                    result.append(inline)
                }
                if let plain = step.plainAppend {
                    plainBuffer.append(plain)
                }
                index = step.nextIndex
                continue
            }
            plainBuffer.append(text[index])
            index = text.index(after: index)
        }

        flushPlainBuffer(&plainBuffer, into: &result)
        return trimBoundaryWhitespace(result)
    }

    internal static func normalizedReferenceLabel(_ rawLabel: String) -> String {
        rawLabel
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
            .lowercased()
    }

    private static func flushPlainBuffer(_ buffer: inout String, into result: inout [DashboardNoteInline]) {
        guard !buffer.isEmpty else {
            return
        }
        if case .text(let previous) = result.last {
            result[result.count - 1] = .text(previous + buffer)
        } else {
            result.append(.text(buffer))
        }
        buffer = ""
    }

    private static func parseSpecialInline(
        in text: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> NoteInlineStepResult? {
        switch text[index] {
        case "\\":
            return parseBackslashEscape(in: text, at: index)
        case "`":
            return parseInlineCode(in: text, at: index)
        case "!":
            return skipEmbeddedImage(in: text, at: index, referenceLinks: referenceLinks)
        case "<":
            return parseAutolinkOrSkipHTML(in: text, at: index)
        case "[":
            return parseSafeLink(in: text, at: index, referenceLinks: referenceLinks)
        case "*", "_":
            return parseEmphasisStep(in: text, at: index)
        case "~":
            return parseStrikethroughStep(in: text, at: index)
        default:
            return nil
        }
    }

    private static func parseBackslashEscape(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        let next = text.index(after: index)
        guard next < text.endIndex else {
            return nil
        }
        return NoteInlineStepResult(
            emittedInline: nil,
            plainAppend: String(text[next]),
            nextIndex: text.index(after: next)
        )
    }

    private static func parseInlineCode(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        var tickCount = 0
        var cursor = index
        while cursor < text.endIndex, text[cursor] == "`" {
            tickCount += 1
            cursor = text.index(after: cursor)
        }
        guard let closingRange = findMatchingBacktickFence(in: text, from: cursor, tickCount: tickCount) else {
            return nil
        }
        var codeText = String(text[cursor..<closingRange.lowerBound])
        let shouldStripPadding =
            tickCount > 1
            && codeText.hasPrefix(" ")
            && codeText.hasSuffix(" ")
            && codeText.contains { $0 != " " }
        if shouldStripPadding {
            codeText.removeFirst()
            codeText.removeLast()
        }
        let inline: DashboardNoteInline? = codeText.isEmpty ? nil : .code(codeText)
        return NoteInlineStepResult(
            emittedInline: inline,
            plainAppend: nil,
            nextIndex: closingRange.upperBound
        )
    }

    private static func findMatchingBacktickFence(
        in text: String,
        from start: String.Index,
        tickCount: Int
    ) -> Range<String.Index>? {
        var cursor = start
        while cursor < text.endIndex {
            if text[cursor] == "`" {
                let runStart = cursor
                var count = 0
                while cursor < text.endIndex, text[cursor] == "`" {
                    count += 1
                    cursor = text.index(after: cursor)
                }
                if count == tickCount {
                    return runStart..<cursor
                }
                continue
            }
            cursor = text.index(after: cursor)
        }
        return nil
    }

    private static func parseEmphasisStep(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        guard let formatted = parseEmphasisSpan(in: text, from: index) else {
            return nil
        }
        return NoteInlineStepResult(
            emittedInline: formatted.inline,
            plainAppend: nil,
            nextIndex: formatted.nextIndex
        )
    }

    private static func parseStrikethroughStep(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        guard text[index...].hasPrefix("~~"),
            let span = extractDelimitedSpan(in: text, from: index, delimiter: "~~")
        else {
            return nil
        }
        return NoteInlineStepResult(
            emittedInline: .strikethrough(span.content),
            plainAppend: nil,
            nextIndex: span.nextIndex
        )
    }

    private static func parseEmphasisSpan(
        in text: String,
        from start: String.Index
    ) -> (inline: DashboardNoteInline, nextIndex: String.Index)? {
        let slice = text[start...]
        if slice.hasPrefix("***") {
            return matchEmphasis(in: text, from: start, delimiter: "***") { .strongEmphasis($0) }
        }
        if slice.hasPrefix("**") {
            return matchEmphasis(in: text, from: start, delimiter: "**") { .strong($0) }
        }
        if slice.hasPrefix("__") {
            return matchBoundaryEmphasis(in: text, from: start, delimiter: "__") { .strong($0) }
        }
        if slice.hasPrefix("*") {
            return matchEmphasis(in: text, from: start, delimiter: "*") { .emphasis($0) }
        }
        if slice.hasPrefix("_") {
            return matchBoundaryEmphasis(in: text, from: start, delimiter: "_") { .emphasis($0) }
        }
        return nil
    }

    private static func matchEmphasis(
        in text: String,
        from start: String.Index,
        delimiter: String,
        wrap: (String) -> DashboardNoteInline
    ) -> (inline: DashboardNoteInline, nextIndex: String.Index)? {
        guard let span = extractDelimitedSpan(in: text, from: start, delimiter: delimiter) else {
            return nil
        }
        return (wrap(span.content), span.nextIndex)
    }

    private static func matchBoundaryEmphasis(
        in text: String,
        from start: String.Index,
        delimiter: String,
        wrap: (String) -> DashboardNoteInline
    ) -> (inline: DashboardNoteInline, nextIndex: String.Index)? {
        guard isWordBoundaryBefore(start, in: text) else {
            return nil
        }
        guard let span = extractDelimitedSpan(in: text, from: start, delimiter: delimiter) else {
            return nil
        }
        guard isWordBoundaryAfter(span.nextIndex, in: text) else {
            return nil
        }
        return (wrap(span.content), span.nextIndex)
    }

    private static func extractDelimitedSpan(
        in text: String,
        from start: String.Index,
        delimiter: String
    ) -> (content: String, nextIndex: String.Index)? {
        let contentStart = text.index(start, offsetBy: delimiter.count)
        guard contentStart < text.endIndex, !text[contentStart].isWhitespace else {
            return nil
        }
        guard let closingRange = text.range(of: delimiter, range: contentStart..<text.endIndex) else {
            return nil
        }
        let rawContent = String(text[contentStart..<closingRange.lowerBound])
        guard !rawContent.isEmpty, let lastCharacter = rawContent.last, !lastCharacter.isWhitespace else {
            return nil
        }
        let cleanContent = stripHTMLTags(from: rawContent)
        guard !cleanContent.isEmpty else {
            return nil
        }
        return (cleanContent, closingRange.upperBound)
    }

    private static func isWordBoundaryBefore(_ index: String.Index, in text: String) -> Bool {
        guard index > text.startIndex else {
            return true
        }
        let previous = text[text.index(before: index)]
        return !previous.isLetter && !previous.isNumber
    }

    private static func isWordBoundaryAfter(_ index: String.Index, in text: String) -> Bool {
        guard index < text.endIndex else {
            return true
        }
        let next = text[index]
        return !next.isLetter && !next.isNumber
    }

    private static func trimBoundaryWhitespace(_ inlines: [DashboardNoteInline]) -> [DashboardNoteInline] {
        var items = inlines
        while let first = items.first, case .text(let value) = first {
            let trimmed = value.drop(while: { $0.isWhitespace })
            if trimmed.isEmpty {
                items.removeFirst()
            } else {
                items[0] = .text(String(trimmed))
                break
            }
        }
        while let last = items.last, case .text(let value) = last {
            var trimmed = value
            while trimmed.last?.isWhitespace == true {
                trimmed.removeLast()
            }
            if trimmed.isEmpty {
                items.removeLast()
            } else {
                items[items.count - 1] = .text(trimmed)
                break
            }
        }
        return items
    }
}
