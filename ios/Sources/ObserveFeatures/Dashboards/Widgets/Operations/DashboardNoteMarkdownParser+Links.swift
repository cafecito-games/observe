// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

private struct NoteParsedLink: Sendable {
    let rawLabel: String
    let destination: String
    let nextIndex: String.Index
}

extension DashboardNoteMarkdownParser {
    internal static func skipEmbeddedImage(
        in text: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> NoteInlineStepResult? {
        let next = text.index(after: index)
        guard next < text.endIndex, text[next] == "[" else {
            return nil
        }
        guard let imageEnd = skipMarkdownImage(in: text, from: index, referenceLinks: referenceLinks) else {
            return nil
        }
        return NoteInlineStepResult(emittedInline: nil, plainAppend: nil, nextIndex: imageEnd)
    }

    internal static func parseAutolinkOrSkipHTML(
        in text: String,
        at index: String.Index
    ) -> NoteInlineStepResult? {
        if let autolinkStep = parseAutolink(in: text, at: index) {
            return autolinkStep
        }
        guard let tagEnd = findHTMLTagEnd(in: text, from: index) else {
            return nil
        }
        return NoteInlineStepResult(emittedInline: nil, plainAppend: nil, nextIndex: tagEnd)
    }

    internal static func parseSafeLink(
        in text: String,
        at index: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> NoteInlineStepResult? {
        if let parsed = parseMarkdownLink(in: text, from: index) {
            return resolveLinkStep(
                rawLabel: parsed.rawLabel,
                safeURL: DashboardNoteURLValidator.validatedExternalURL(from: parsed.destination),
                nextIndex: parsed.nextIndex,
                referenceLinks: referenceLinks
            )
        }
        return parseReferenceLink(in: text, from: index, referenceLinks: referenceLinks)
    }

    internal static func extractLinkDestination(from rawTarget: String) -> String {
        if rawTarget.hasPrefix("<"), let closing = rawTarget.firstIndex(of: ">") {
            return String(rawTarget[rawTarget.index(after: rawTarget.startIndex)..<closing])
        }
        var target = rawTarget
        if let quoteStart = target.range(of: " \"") ?? target.range(of: " '") {
            target = String(target[..<quoteStart.lowerBound])
        }
        return target.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func parseAutolink(in text: String, at start: String.Index) -> NoteInlineStepResult? {
        let contentStart = text.index(after: start)
        guard contentStart < text.endIndex,
            let closingBracket = text[contentStart...].firstIndex(of: ">")
        else {
            return nil
        }
        let inner = String(text[contentStart..<closingBracket])
        guard !inner.isEmpty,
            !inner.contains(where: { $0.isWhitespace || $0 == "<" }),
            looksLikeAutolink(inner)
        else {
            return nil
        }
        let nextIndex = text.index(after: closingBracket)
        if let safeURL = DashboardNoteURLValidator.validatedExternalURL(from: inner) {
            return NoteInlineStepResult(
                emittedInline: .link(label: safeURL.absoluteString, url: safeURL),
                plainAppend: nil,
                nextIndex: nextIndex
            )
        }
        if isSuppressedAutolinkScheme(inner) {
            return NoteInlineStepResult(emittedInline: nil, plainAppend: nil, nextIndex: nextIndex)
        }
        return NoteInlineStepResult(emittedInline: nil, plainAppend: inner, nextIndex: nextIndex)
    }

    private static func looksLikeAutolink(_ candidate: String) -> Bool {
        if let colonIndex = candidate.firstIndex(of: ":") {
            let scheme = candidate[..<colonIndex]
            guard scheme.count >= 2, let first = scheme.first, first.isASCII, first.isLetter else {
                return false
            }
            return scheme.allSatisfy { character in
                character.isASCII && (character.isLetter || character.isNumber || "+.-".contains(character))
            }
        }
        if let atIndex = candidate.firstIndex(of: "@") {
            let localPart = candidate[..<atIndex]
            let domainPart = candidate[candidate.index(after: atIndex)...]
            return !localPart.isEmpty && domainPart.contains(".") && !domainPart.hasPrefix(".")
        }
        return false
    }

    private static func isSuppressedAutolinkScheme(_ candidate: String) -> Bool {
        guard let colonIndex = candidate.firstIndex(of: ":") else {
            return false
        }
        let scheme = candidate[..<colonIndex].lowercased()
        return scheme == "javascript" || scheme == "data" || scheme == "vbscript"
    }

    private static func parseReferenceLink(
        in text: String,
        from start: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> NoteInlineStepResult? {
        guard let closeBracket = findMatchingBracket(in: text, openIndex: start) else {
            return nil
        }
        let rawLabel = String(text[text.index(after: start)..<closeBracket])
        let afterBracket = text.index(after: closeBracket)

        if afterBracket < text.endIndex, text[afterBracket] == "[" {
            if let closeRef = findMatchingBracket(in: text, openIndex: afterBracket) {
                let rawRef = String(text[text.index(after: afterBracket)..<closeRef])
                let lookupKey = normalizedReferenceLabel(rawRef.isEmpty ? rawLabel : rawRef)
                guard let target = referenceLinks[lookupKey] else {
                    return nil
                }
                let safeURL: URL? = if case .safe(let url) = target { url } else { nil }
                return resolveLinkStep(
                    rawLabel: rawLabel,
                    safeURL: safeURL,
                    nextIndex: text.index(after: closeRef),
                    referenceLinks: referenceLinks
                )
            }
        }

        let shortcutKey = normalizedReferenceLabel(rawLabel)
        guard let target = referenceLinks[shortcutKey] else {
            return nil
        }
        let safeURL: URL? = if case .safe(let url) = target { url } else { nil }
        return resolveLinkStep(
            rawLabel: rawLabel,
            safeURL: safeURL,
            nextIndex: afterBracket,
            referenceLinks: referenceLinks
        )
    }

    private static func resolveLinkStep(
        rawLabel: String,
        safeURL: URL?,
        nextIndex: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> NoteInlineStepResult {
        let sanitizedLabel = stripInlineMarkupToPlainText(rawLabel, referenceLinks: referenceLinks)
        if !sanitizedLabel.isEmpty, let safeURL {
            return NoteInlineStepResult(
                emittedInline: .link(label: sanitizedLabel, url: safeURL),
                plainAppend: nil,
                nextIndex: nextIndex
            )
        }
        return NoteInlineStepResult(
            emittedInline: nil,
            plainAppend: sanitizedLabel.isEmpty ? nil : sanitizedLabel,
            nextIndex: nextIndex
        )
    }

    private static func skipMarkdownImage(
        in text: String,
        from start: String.Index,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> String.Index? {
        let openBracket = text.index(after: start)
        guard let closeBracket = findMatchingBracket(in: text, openIndex: openBracket) else {
            return nil
        }
        let afterBracket = text.index(after: closeBracket)
        if afterBracket < text.endIndex {
            if text[afterBracket] == "(" {
                return findMatchingParenthesis(in: text, openIndex: afterBracket).map { text.index(after: $0) }
            }
            if text[afterBracket] == "[" {
                return findMatchingBracket(in: text, openIndex: afterBracket).map { text.index(after: $0) }
            }
        }
        let altText = String(text[text.index(after: openBracket)..<closeBracket])
        let lookupKey = normalizedReferenceLabel(altText)
        return referenceLinks[lookupKey] != nil ? afterBracket : nil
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
            let character = text[cursor]
            if character == "\\" {
                let next = text.index(after: cursor)
                cursor = next < text.endIndex ? text.index(after: next) : next
                continue
            }
            if character == open {
                depth += 1
            } else if character == close {
                depth -= 1
                if depth == 0 {
                    return cursor
                }
            }
            cursor = text.index(after: cursor)
        }
        return nil
    }

    private static func stripInlineMarkupToPlainText(
        _ raw: String,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> String {
        let strippedHTML = stripHTMLTags(from: raw)
        var result = ""
        var index = strippedHTML.startIndex
        while index < strippedHTML.endIndex {
            if strippedHTML[index] == "!" {
                if let step = skipEmbeddedImage(in: strippedHTML, at: index, referenceLinks: referenceLinks) {
                    index = step.nextIndex
                    continue
                }
            }
            result.append(strippedHTML[index])
            index = strippedHTML.index(after: index)
        }
        return result.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
