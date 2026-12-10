// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

private struct NoteParsedLink: Sendable {
    let rawLabel: String
    let destination: String
    let nextIndex: String.Index
}

private struct NoteInlineStepResult {
    let emittedInline: DashboardNoteInline?
    let plainAppend: String?
    let nextIndex: String.Index
}

extension DashboardNoteMarkdownParser {
    internal static func parseInlines(_ text: String) -> [DashboardNoteInline] {
        var result: [DashboardNoteInline] = []
        var plainBuffer = ""
        var index = text.startIndex

        while index < text.endIndex {
            if let step = parseSpecialInline(in: text, at: index) {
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

    private static func parseSpecialInline(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        let character = text[index]
        switch character {
        case "\\":
            return parseBackslashEscape(in: text, at: index)
        case "`":
            return parseInlineCode(in: text, at: index)
        case "!":
            return skipEmbeddedImage(in: text, at: index)
        case "<":
            return skipRawHTMLTag(in: text, at: index)
        case "[":
            return parseSafeLink(in: text, at: index)
        case "*", "_":
            return parseEmphasisStep(in: text, at: index)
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
        let afterOpen = text.index(after: index)
        guard let closing = text[afterOpen...].firstIndex(of: "`") else {
            return nil
        }
        let codeText = String(text[afterOpen..<closing])
        let inline: DashboardNoteInline? = codeText.isEmpty ? nil : .code(codeText)
        return NoteInlineStepResult(
            emittedInline: inline,
            plainAppend: nil,
            nextIndex: text.index(after: closing)
        )
    }

    private static func skipEmbeddedImage(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        let next = text.index(after: index)
        guard next < text.endIndex, text[next] == "[" else {
            return nil
        }
        guard let imageEnd = skipMarkdownImage(in: text, from: index) else {
            return nil
        }
        return NoteInlineStepResult(emittedInline: nil, plainAppend: nil, nextIndex: imageEnd)
    }

    private static func skipRawHTMLTag(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        guard let tagEnd = findHTMLTagEnd(in: text, from: index) else {
            return nil
        }
        return NoteInlineStepResult(emittedInline: nil, plainAppend: nil, nextIndex: tagEnd)
    }

    private static func parseSafeLink(in text: String, at index: String.Index) -> NoteInlineStepResult? {
        guard let parsed = parseMarkdownLink(in: text, from: index) else {
            return nil
        }
        let sanitizedLabel = stripInlineMarkupToPlainText(parsed.rawLabel)
        let safeURL = DashboardNoteURLValidator.validatedExternalURL(from: parsed.destination)
        if !sanitizedLabel.isEmpty, let safeURL {
            return NoteInlineStepResult(
                emittedInline: .link(label: sanitizedLabel, url: safeURL),
                plainAppend: nil,
                nextIndex: parsed.nextIndex
            )
        }
        return NoteInlineStepResult(
            emittedInline: nil,
            plainAppend: sanitizedLabel.isEmpty ? nil : sanitizedLabel,
            nextIndex: parsed.nextIndex
        )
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

    private static func skipMarkdownImage(in text: String, from start: String.Index) -> String.Index? {
        let openBracket = text.index(after: start)
        guard let closeBracket = findMatchingBracket(in: text, openIndex: openBracket) else {
            return nil
        }
        let afterBracket = text.index(after: closeBracket)
        guard afterBracket < text.endIndex else {
            return nil
        }
        if text[afterBracket] == "(" {
            return findMatchingParenthesis(in: text, openIndex: afterBracket).map { text.index(after: $0) }
        }
        if text[afterBracket] == "[" {
            return findMatchingBracket(in: text, openIndex: afterBracket).map { text.index(after: $0) }
        }
        return nil
    }

    private static func parseMarkdownLink(in text: String, from start: String.Index) -> NoteParsedLink? {
        guard let closeBracket = findMatchingBracket(in: text, openIndex: start) else {
            return nil
        }
        let afterBracket = text.index(after: closeBracket)
        guard afterBracket < text.endIndex, text[afterBracket] == "(" else {
            return nil
        }
        guard let closeParen = findMatchingParenthesis(in: text, openIndex: afterBracket) else {
            return nil
        }

        let rawLabel = String(text[text.index(after: start)..<closeBracket])
        let rawTarget = String(text[text.index(after: afterBracket)..<closeParen])
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return NoteParsedLink(
            rawLabel: rawLabel,
            destination: extractLinkDestination(from: rawTarget),
            nextIndex: text.index(after: closeParen)
        )
    }

    private static func extractLinkDestination(from rawTarget: String) -> String {
        if rawTarget.hasPrefix("<"), let closing = rawTarget.firstIndex(of: ">") {
            return String(rawTarget[rawTarget.index(after: rawTarget.startIndex)..<closing])
        }
        var target = rawTarget
        if let quoteStart = target.range(of: " \"") ?? target.range(of: " '") {
            target = String(target[..<quoteStart.lowerBound])
        }
        return target.trimmingCharacters(in: .whitespacesAndNewlines)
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
        guard !rawContent.isEmpty, let lastChar = rawContent.last, !lastChar.isWhitespace else {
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

    private static func findMatchingBracket(in text: String, openIndex: String.Index) -> String.Index? {
        findMatchingDelimiter(in: text, openIndex: openIndex, open: "[", close: "]")
    }

    private static func findMatchingParenthesis(in text: String, openIndex: String.Index) -> String.Index? {
        findMatchingDelimiter(in: text, openIndex: openIndex, open: "(", close: ")")
    }

    private static func findMatchingDelimiter(
        in text: String,
        openIndex: String.Index,
        open: Character,
        close: Character
    ) -> String.Index? {
        var depth = 0
        var cursor = openIndex
        while cursor < text.endIndex {
            let char = text[cursor]
            if char == "\\" {
                let next = text.index(after: cursor)
                cursor = next < text.endIndex ? text.index(after: next) : next
                continue
            }
            if char == open {
                depth += 1
            } else if char == close {
                depth -= 1
                if depth == 0 {
                    return cursor
                }
            }
            cursor = text.index(after: cursor)
        }
        return nil
    }

    private static func stripInlineMarkupToPlainText(_ raw: String) -> String {
        let strippedHTML = stripHTMLTags(from: raw)
        var result = ""
        var index = strippedHTML.startIndex
        while index < strippedHTML.endIndex {
            if strippedHTML[index] == "!", let step = skipEmbeddedImage(in: strippedHTML, at: index) {
                index = step.nextIndex
                continue
            }
            result.append(strippedHTML[index])
            index = strippedHTML.index(after: index)
        }
        return result.trimmingCharacters(in: .whitespacesAndNewlines)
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
