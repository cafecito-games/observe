// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct NoteDangerousTagMatch: Sendable {
    let name: String
    let afterTag: String.Index
    let isSelfClosing: Bool
}

extension DashboardNoteMarkdownParser {
    internal static let dangerousBlockTags = ["script", "style", "iframe", "object", "embed", "svg"]

    internal static func stripDangerousContainerTags(
        from line: String,
        enteringSuppressedTag: inout String?
    ) -> String {
        var output = ""
        var index = line.startIndex
        var inBackticks = false

        while index < line.endIndex {
            if line[index] == "`" {
                inBackticks.toggle()
                output.append(line[index])
                index = line.index(after: index)
                continue
            }
            if !inBackticks && line[index] == "<" {
                if let skippedTo = skipDangerousOpening(
                    in: line,
                    at: index,
                    enteringSuppressedTag: &enteringSuppressedTag
                ) {
                    index = skippedTo
                    continue
                }
            }
            output.append(line[index])
            index = line.index(after: index)
        }
        return output
    }

    internal static func endOfClosingMarker(
        for suppressedTag: String,
        in line: String,
        from start: String.Index? = nil
    ) -> String.Index? {
        let searchStart = start ?? line.startIndex
        if suppressedTag == "!--" {
            return line.range(of: "-->", range: searchStart..<line.endIndex)?.upperBound
        }
        let marker = "</\(suppressedTag)"
        guard let range = line.range(of: marker, options: [.caseInsensitive], range: searchStart..<line.endIndex) else {
            return nil
        }
        guard let closeBracket = line[range.upperBound...].firstIndex(of: ">") else {
            return nil
        }
        return line.index(after: closeBracket)
    }

    /// Detects real HTML tags (`<tag>`, `</tag>`, `<img src=...>`, `<!-- ... -->`) while preserving
    /// mathematical comparisons like `p99 < 800` or `latency < 50ms`.
    internal static func findHTMLTagEnd(in text: String, from start: String.Index) -> String.Index? {
        guard start < text.endIndex, text[start] == "<" else {
            return nil
        }
        let afterOpen = text.index(after: start)
        guard afterOpen < text.endIndex else {
            return nil
        }
        if text[start...].hasPrefix("<!--") {
            let commentBodyStart = text.index(start, offsetBy: 4)
            return text.range(of: "-->", range: commentBodyStart..<text.endIndex)?.upperBound ?? text.endIndex
        }
        guard let nameBoundary = scanTagNameBoundary(in: text, from: afterOpen) else {
            return nil
        }
        return scanToTagClosingBracket(in: text, from: nameBoundary)
    }

    internal static func stripHTMLTags(from text: String) -> String {
        var output = ""
        var index = text.startIndex
        while index < text.endIndex {
            if text[index] == "<", let tagEnd = findHTMLTagEnd(in: text, from: index) {
                index = tagEnd
                continue
            }
            output.append(text[index])
            index = text.index(after: index)
        }
        return output
    }

    private static func skipDangerousOpening(
        in line: String,
        at index: String.Index,
        enteringSuppressedTag: inout String?
    ) -> String.Index? {
        if line[index...].hasPrefix("<!--") {
            let commentBodyStart = line.index(index, offsetBy: 4)
            if let commentEnd = line.range(of: "-->", range: commentBodyStart..<line.endIndex) {
                return commentEnd.upperBound
            }
            enteringSuppressedTag = "!--"
            return line.endIndex
        }
        guard let matchedTag = matchOpeningDangerousTag(in: line, at: index) else {
            return nil
        }
        if matchedTag.isSelfClosing {
            return matchedTag.afterTag
        }
        if let closeEnd = endOfClosingMarker(for: matchedTag.name, in: line, from: matchedTag.afterTag) {
            return closeEnd
        }
        enteringSuppressedTag = matchedTag.name
        return line.endIndex
    }

    private static func matchOpeningDangerousTag(
        in line: String,
        at start: String.Index
    ) -> NoteDangerousTagMatch? {
        guard let tagEnd = findHTMLTagEnd(in: line, from: start) else {
            return nil
        }
        let innerStart = line.index(after: start)
        var nameEnd = innerStart
        while nameEnd < tagEnd, line[nameEnd].isLetter {
            nameEnd = line.index(after: nameEnd)
        }
        let tagName = line[innerStart..<nameEnd].lowercased()
        guard dangerousBlockTags.contains(tagName) else {
            return nil
        }
        let isSelfClosing =
            tagName == "embed"
            || line[start..<tagEnd].trimmingCharacters(in: .whitespaces).hasSuffix("/>")
        return NoteDangerousTagMatch(name: tagName, afterTag: tagEnd, isSelfClosing: isSelfClosing)
    }

    private static func scanTagNameBoundary(in text: String, from afterOpen: String.Index) -> String.Index? {
        var cursor = afterOpen
        if text[cursor] == "/" || text[cursor] == "!" {
            cursor = text.index(after: cursor)
        }
        guard cursor < text.endIndex, isASCIIAlpha(text[cursor]) else {
            return nil
        }
        while cursor < text.endIndex, isTagNameCharacter(text[cursor]) {
            cursor = text.index(after: cursor)
        }
        guard cursor < text.endIndex else {
            return nil
        }
        let boundaryChar = text[cursor]
        let isValidBoundary = boundaryChar == ">" || boundaryChar == "/" || boundaryChar.isWhitespace
        return isValidBoundary ? cursor : nil
    }

    private static func scanToTagClosingBracket(in text: String, from start: String.Index) -> String.Index? {
        var cursor = start
        while cursor < text.endIndex {
            let char = text[cursor]
            if char == ">" {
                return text.index(after: cursor)
            }
            if char == "<" || char == "\n" {
                return nil
            }
            cursor = text.index(after: cursor)
        }
        return nil
    }

    private static func isASCIIAlpha(_ char: Character) -> Bool {
        guard let scalar = char.unicodeScalars.first, char.unicodeScalars.count == 1 else {
            return false
        }
        return (scalar.value >= 65 && scalar.value <= 90) || (scalar.value >= 97 && scalar.value <= 122)
    }

    private static func isTagNameCharacter(_ char: Character) -> Bool {
        isASCIIAlpha(char) || char.isNumber || char == "-" || char == ":"
    }
}
