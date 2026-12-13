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

private struct NoteDelimitedSpanSpec {
    let delimiter: String
    let requireWordBoundary: Bool
    let referenceLinks: [String: NoteReferenceLinkTarget]
    let depth: Int
}

private struct NoteEmphasisCandidate {
    let delimiter: String
    let requireWordBoundary: Bool
    let wrap: (String) -> DashboardNoteInline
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
            return parseEmphasisStep(in: text, at: index, referenceLinks: referenceLinks)
        case "~":
            return parseStrikethroughStep(in: text, at: index, referenceLinks: referenceLinks)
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

    internal static let maxInlineNestingDepth = 8

    internal static func parseEmphasisStep(
        in text: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget],
        depth: Int = 0
    ) -> NoteInlineStepResult? {
        guard depth < maxInlineNestingDepth,
            let formatted = parseEmphasisSpan(
                in: text,
                from: index,
                referenceLinks: referenceLinks,
                depth: depth
            )
        else {
            return nil
        }
        return NoteInlineStepResult(
            emittedInline: formatted.inline,
            plainAppend: nil,
            nextIndex: formatted.nextIndex
        )
    }

    internal static func parseStrikethroughStep(
        in text: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget],
        depth: Int = 0
    ) -> NoteInlineStepResult? {
        guard depth < maxInlineNestingDepth else {
            return nil
        }
        let spec = NoteDelimitedSpanSpec(
            delimiter: "~~",
            requireWordBoundary: false,
            referenceLinks: referenceLinks,
            depth: depth
        )
        guard text[index...].hasPrefix("~~"),
            let span = extractDelimitedSpan(in: text, from: index, spec: spec)
        else {
            return nil
        }
        return NoteInlineStepResult(
            emittedInline: span.content.map { .strikethrough($0) },
            plainAppend: nil,
            nextIndex: span.nextIndex
        )
    }

    internal static func parseEmphasisSpan(
        in text: String,
        from start: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget],
        depth: Int = 0
    ) -> (inline: DashboardNoteInline?, nextIndex: String.Index)? {
        let candidates = [
            NoteEmphasisCandidate(delimiter: "***", requireWordBoundary: false) { .strongEmphasis($0) },
            NoteEmphasisCandidate(delimiter: "**", requireWordBoundary: false) { .strong($0) },
            NoteEmphasisCandidate(delimiter: "__", requireWordBoundary: true) { .strong($0) },
            NoteEmphasisCandidate(delimiter: "*", requireWordBoundary: false) { .emphasis($0) },
            NoteEmphasisCandidate(delimiter: "_", requireWordBoundary: true) { .emphasis($0) },
        ]
        let slice = text[start...]
        for candidate in candidates where slice.hasPrefix(candidate.delimiter) {
            let spec = NoteDelimitedSpanSpec(
                delimiter: candidate.delimiter,
                requireWordBoundary: candidate.requireWordBoundary,
                referenceLinks: referenceLinks,
                depth: depth
            )
            return matchEmphasis(in: text, from: start, spec: spec, wrap: candidate.wrap)
        }
        return nil
    }

    private static func matchEmphasis(
        in text: String,
        from start: String.Index,
        spec: NoteDelimitedSpanSpec,
        wrap: (String) -> DashboardNoteInline
    ) -> (inline: DashboardNoteInline?, nextIndex: String.Index)? {
        if spec.requireWordBoundary && !isWordBoundaryBefore(start, in: text) {
            return nil
        }
        guard let span = extractDelimitedSpan(in: text, from: start, spec: spec) else {
            return nil
        }
        return (span.content.map(wrap), span.nextIndex)
    }

    private static func extractDelimitedSpan(
        in text: String,
        from start: String.Index,
        spec: NoteDelimitedSpanSpec
    ) -> (content: String?, nextIndex: String.Index)? {
        let contentStart = text.index(start, offsetBy: spec.delimiter.count)
        guard contentStart < text.endIndex, !text[contentStart].isWhitespace else {
            return nil
        }
        guard let closingRange = findClosingDelimiter(in: text, from: contentStart, spec: spec) else {
            return nil
        }
        let rawContent = String(text[contentStart..<closingRange.lowerBound])
        guard !rawContent.isEmpty, let lastCharacter = rawContent.last, !lastCharacter.isWhitespace else {
            return nil
        }
        let cleanContent = stripInlineMarkupToPlainText(
            rawContent,
            referenceLinks: spec.referenceLinks,
            depth: spec.depth + 1
        )
        return (cleanContent.isEmpty ? nil : cleanContent, closingRange.upperBound)
    }

    private static func findClosingDelimiter(
        in text: String,
        from start: String.Index,
        spec: NoteDelimitedSpanSpec
    ) -> Range<String.Index>? {
        var cursor = start
        while cursor < text.endIndex {
            if text[cursor] == "\\" {
                let next = text.index(after: cursor)
                cursor = next < text.endIndex ? text.index(after: next) : next
                continue
            }
            if text[cursor] == "!" {
                if let step = skipEmbeddedImage(in: text, at: cursor, referenceLinks: spec.referenceLinks) {
                    cursor = step.nextIndex
                    continue
                }
            }
            if text[cursor...].hasPrefix(spec.delimiter) {
                let upperBound = text.index(cursor, offsetBy: spec.delimiter.count)
                if !spec.requireWordBoundary || isWordBoundaryAfter(upperBound, in: text) {
                    return cursor..<upperBound
                }
            }
            cursor = text.index(after: cursor)
        }
        return nil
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

    internal static func stripInlineMarkupToPlainText(
        _ raw: String,
        referenceLinks: [String: NoteReferenceLinkTarget],
        depth: Int = 0
    ) -> String {
        var result = ""
        var index = raw.startIndex
        while index < raw.endIndex {
            if let step = stripInlineMarkupStep(in: raw, at: index, referenceLinks: referenceLinks, depth: depth) {
                if let plain = step.plainAppend {
                    result.append(plain)
                } else if let inline = step.emittedInline {
                    result.append(inline.plainText)
                }
                index = step.nextIndex
                continue
            }
            result.append(raw[index])
            index = raw.index(after: index)
        }
        return result.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func stripInlineMarkupStep(
        in raw: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget],
        depth: Int
    ) -> NoteInlineStepResult? {
        switch raw[index] {
        case "\\":
            let next = raw.index(after: index)
            guard next < raw.endIndex else { return nil }
            return NoteInlineStepResult(
                emittedInline: nil,
                plainAppend: String(raw[next]),
                nextIndex: raw.index(after: next)
            )
        case "!":
            return skipEmbeddedImage(in: raw, at: index, referenceLinks: referenceLinks)
        case "<":
            return parseAutolinkOrSkipHTML(in: raw, at: index)
        case "*", "_":
            return parseEmphasisStep(in: raw, at: index, referenceLinks: referenceLinks, depth: depth)
        case "~":
            return parseStrikethroughStep(in: raw, at: index, referenceLinks: referenceLinks, depth: depth)
        default:
            return nil
        }
    }
}
