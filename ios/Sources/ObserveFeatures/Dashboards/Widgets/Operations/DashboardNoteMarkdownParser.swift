// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct NoteFencedCodeResult: Sendable {
    let block: DashboardNoteBlock?
    let nextIndex: Int
    let wasTruncated: Bool
}

private struct NoteBlockParseState {
    let lines: [String]
    var blocks: [DashboardNoteBlock] = []
    var lineIndex: Int = 0
    var activeSuppressedTag: String?
    var isTruncated: Bool = false
}

/// Safe, bounded Markdown parser supporting headings, emphasis, inline/fenced code, lists, and
/// validated `https://` links while stripping raw HTML, scripts, styles, comments, embedded
/// remote images, and unsafe URL schemes.
public enum DashboardNoteMarkdownParser: Sendable {
    /// Maximum raw input characters processed from a single note widget.
    public static let maxSourceCharacters = 16_384
    /// Maximum block-level elements emitted for a single note widget.
    public static let maxBlocks = 80
    /// Maximum lines retained inside a single fenced code block.
    public static let maxCodeBlockLines = 40

    /// Parses untrusted Markdown text into a bounded ``DashboardNoteDocument``.
    public static func parse(_ rawMarkdown: String?) -> DashboardNoteDocument {
        guard let rawMarkdown else {
            return DashboardNoteDocument(blocks: [], isTruncated: false)
        }
        let normalized =
            rawMarkdown
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "\n")

        let initiallyTruncated = normalized.count > maxSourceCharacters
        let boundedInput = initiallyTruncated ? String(normalized.prefix(maxSourceCharacters)) : normalized
        var state = NoteBlockParseState(
            lines: boundedInput.components(separatedBy: "\n"),
            isTruncated: initiallyTruncated
        )

        while state.lineIndex < state.lines.count {
            if state.blocks.count >= maxBlocks {
                state.isTruncated = true
                break
            }
            stepBlockParser(&state)
        }

        return DashboardNoteDocument(blocks: state.blocks, isTruncated: state.isTruncated)
    }

    private static func stepBlockParser(_ state: inout NoteBlockParseState) {
        let line = state.lines[state.lineIndex]
        if let suppressedTag = state.activeSuppressedTag {
            consumeSuppressedLine(line, suppressedTag: suppressedTag, state: &state)
            return
        }

        let trimmed = line.trimmingCharacters(in: .whitespaces)
        if trimmed.hasPrefix("```") {
            let result = parseFencedCodeBlock(lines: state.lines, startIndex: state.lineIndex)
            if let block = result.block {
                state.blocks.append(block)
            }
            state.isTruncated = state.isTruncated || result.wasTruncated
            state.lineIndex = result.nextIndex
            return
        }

        if trimmed.isEmpty {
            state.lineIndex += 1
            return
        }

        let stripped = stripDangerousContainerTags(
            from: line,
            enteringSuppressedTag: &state.activeSuppressedTag
        )
        let cleanTrimmed = stripped.trimmingCharacters(in: .whitespaces)
        guard !cleanTrimmed.isEmpty else {
            state.lineIndex += 1
            return
        }

        parseNonCodeBlock(strippedLine: stripped, cleanTrimmed: cleanTrimmed, state: &state)
    }

    private static func consumeSuppressedLine(
        _ line: String,
        suppressedTag: String,
        state: inout NoteBlockParseState
    ) {
        if let closingEnd = endOfClosingMarker(for: suppressedTag, in: line) {
            state.activeSuppressedTag = nil
            let cleanRemainder = stripDangerousContainerTags(
                from: String(line[closingEnd...]),
                enteringSuppressedTag: &state.activeSuppressedTag
            ).trimmingCharacters(in: .whitespaces)
            if !cleanRemainder.isEmpty {
                parseSingleNonCodeSegment(cleanRemainder, into: &state.blocks)
            }
        }
        state.lineIndex += 1
    }

    private static func parseNonCodeBlock(
        strippedLine: String,
        cleanTrimmed: String,
        state: inout NoteBlockParseState
    ) {
        if let heading = parseHeading(from: cleanTrimmed) {
            state.blocks.append(heading)
            state.lineIndex += 1
            return
        }
        if parseUnorderedListMarker(from: strippedLine) != nil {
            let result = parseUnorderedList(
                lines: state.lines,
                startIndex: state.lineIndex,
                activeSuppressedTag: &state.activeSuppressedTag
            )
            if !result.items.isEmpty {
                state.blocks.append(.unorderedList(result.items))
            }
            state.lineIndex = result.nextIndex
            return
        }
        if parseOrderedListMarker(from: strippedLine) != nil {
            let result = parseOrderedList(
                lines: state.lines,
                startIndex: state.lineIndex,
                activeSuppressedTag: &state.activeSuppressedTag
            )
            if !result.items.isEmpty {
                state.blocks.append(.orderedList(result.items))
            }
            state.lineIndex = result.nextIndex
            return
        }
        let result = parseParagraph(
            lines: state.lines,
            startIndex: state.lineIndex,
            activeSuppressedTag: &state.activeSuppressedTag
        )
        if !result.inlines.isEmpty {
            state.blocks.append(.paragraph(result.inlines))
        }
        state.lineIndex = result.nextIndex
    }

    private static func parseSingleNonCodeSegment(
        _ line: String,
        into blocks: inout [DashboardNoteBlock]
    ) {
        if let heading = parseHeading(from: line) {
            blocks.append(heading)
            return
        }
        let inlines = parseInlines(line)
        if !inlines.isEmpty {
            blocks.append(.paragraph(inlines))
        }
    }

    private static func parseFencedCodeBlock(
        lines: [String],
        startIndex: Int
    ) -> NoteFencedCodeResult {
        var codeLines: [String] = []
        var index = startIndex + 1
        var wasTruncated = false

        while index < lines.count {
            let candidate = lines[index]
            if candidate.trimmingCharacters(in: .whitespaces).hasPrefix("```") {
                index += 1
                break
            }
            if codeLines.count < maxCodeBlockLines {
                codeLines.append(candidate)
            } else {
                wasTruncated = true
            }
            index += 1
        }

        let joined = codeLines.joined(separator: "\n")
        let block: DashboardNoteBlock? =
            joined.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : .codeBlock(joined)
        return NoteFencedCodeResult(block: block, nextIndex: index, wasTruncated: wasTruncated)
    }
}

extension DashboardNoteMarkdownParser {
    internal static func parseHeading(from trimmedLine: String) -> DashboardNoteBlock? {
        var hashCount = 0
        var cursor = trimmedLine.startIndex
        while cursor < trimmedLine.endIndex, trimmedLine[cursor] == "#", hashCount < 6 {
            hashCount += 1
            cursor = trimmedLine.index(after: cursor)
        }
        guard hashCount > 0, cursor < trimmedLine.endIndex, trimmedLine[cursor] == " " else {
            return nil
        }

        let rawContent = String(trimmedLine[trimmedLine.index(after: cursor)...])
            .trimmingCharacters(in: .whitespaces)
        let inlines = parseInlines(rawContent)
        guard !inlines.isEmpty else {
            return nil
        }
        return .heading(level: min(hashCount, 3), inlines: inlines)
    }

    internal static func parseUnorderedListMarker(from line: String) -> String? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.count >= 2 else {
            return nil
        }
        let first = trimmed[trimmed.startIndex]
        let secondIndex = trimmed.index(after: trimmed.startIndex)
        guard first == "-" || first == "*" || first == "+", trimmed[secondIndex] == " " else {
            return nil
        }
        return String(trimmed[trimmed.index(after: secondIndex)...])
    }

    internal static func parseOrderedListMarker(from line: String) -> (number: Int, content: String)? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var cursor = trimmed.startIndex
        while cursor < trimmed.endIndex, trimmed[cursor].isNumber {
            cursor = trimmed.index(after: cursor)
        }
        guard cursor > trimmed.startIndex, cursor < trimmed.endIndex, trimmed[cursor] == "." else {
            return nil
        }
        let afterDot = trimmed.index(after: cursor)
        guard afterDot < trimmed.endIndex, trimmed[afterDot] == " ",
            let number = Int(trimmed[..<cursor])
        else {
            return nil
        }
        return (number, String(trimmed[trimmed.index(after: afterDot)...]))
    }

    internal static func parseUnorderedList(
        lines: [String],
        startIndex: Int,
        activeSuppressedTag: inout String?
    ) -> (items: [[DashboardNoteInline]], nextIndex: Int) {
        var items: [[DashboardNoteInline]] = []
        var index = startIndex

        while index < lines.count {
            let stripped = stripDangerousContainerTags(
                from: lines[index],
                enteringSuppressedTag: &activeSuppressedTag
            )
            if activeSuppressedTag != nil {
                index += 1
                break
            }
            guard let content = parseUnorderedListMarker(from: stripped) else {
                break
            }
            let inlines = parseInlines(content)
            if !inlines.isEmpty {
                items.append(inlines)
            }
            index += 1
        }
        return (items, index)
    }

    internal static func parseOrderedList(
        lines: [String],
        startIndex: Int,
        activeSuppressedTag: inout String?
    ) -> (items: [DashboardNoteOrderedListItem], nextIndex: Int) {
        var items: [DashboardNoteOrderedListItem] = []
        var index = startIndex

        while index < lines.count {
            let stripped = stripDangerousContainerTags(
                from: lines[index],
                enteringSuppressedTag: &activeSuppressedTag
            )
            if activeSuppressedTag != nil {
                index += 1
                break
            }
            guard let parsed = parseOrderedListMarker(from: stripped) else {
                break
            }
            let inlines = parseInlines(parsed.content)
            if !inlines.isEmpty {
                items.append(DashboardNoteOrderedListItem(number: parsed.number, inlines: inlines))
            }
            index += 1
        }
        return (items, index)
    }

    internal static func parseParagraph(
        lines: [String],
        startIndex: Int,
        activeSuppressedTag: inout String?
    ) -> (inlines: [DashboardNoteInline], nextIndex: Int) {
        var collectedLines: [String] = []
        var index = startIndex

        while index < lines.count {
            let rawLine = lines[index]
            let rawTrimmed = rawLine.trimmingCharacters(in: .whitespaces)
            if rawTrimmed.isEmpty || rawTrimmed.hasPrefix("```") {
                break
            }
            let stripped = stripDangerousContainerTags(
                from: rawLine,
                enteringSuppressedTag: &activeSuppressedTag
            )
            let trimmed = stripped.trimmingCharacters(in: .whitespaces)
            if index > startIndex && startsDifferentBlock(stripped: stripped, trimmed: trimmed) {
                break
            }
            if !trimmed.isEmpty {
                collectedLines.append(trimmed)
            }
            index += 1
            if activeSuppressedTag != nil {
                break
            }
        }

        return (parseInlines(collectedLines.joined(separator: " ")), index)
    }

    private static func startsDifferentBlock(stripped: String, trimmed: String) -> Bool {
        parseHeading(from: trimmed) != nil
            || parseUnorderedListMarker(from: stripped) != nil
            || parseOrderedListMarker(from: stripped) != nil
    }
}
