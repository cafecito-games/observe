// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct NoteParsedBlock: Sendable {
    let block: DashboardNoteBlock
    let sanitizedMarkdown: String
}

internal struct NoteFencedCodeResult: Sendable {
    let parsedBlock: NoteParsedBlock?
    let nextIndex: Int
    let wasTruncated: Bool
}

internal struct NoteBlockParseResult: Sendable {
    let parsedBlocks: [NoteParsedBlock]
    let isTruncated: Bool
}

internal struct NoteBlockParseState {
    let lines: [String]
    let referenceLinks: [String: NoteReferenceLinkTarget]
    let definitionLineIndices: Set<Int>
    let depth: Int
    let maxBlockCount: Int
    var parsedBlocks: [NoteParsedBlock] = []
    var lineIndex: Int = 0
    var activeSuppressedTag: String?
    var isTruncated: Bool = false
}

/// Safe, bounded Markdown parser supporting headings, emphasis, strikethrough, inline/fenced code,
/// block quotes, GFM pipe tables, nested lists, read-only task lists, thematic breaks, and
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
            return DashboardNoteDocument(blocks: [], sanitizedMarkdown: "", isTruncated: false)
        }
        let normalized =
            rawMarkdown
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "\n")

        let initiallyTruncated = normalized.count > maxSourceCharacters
        let boundedInput = initiallyTruncated ? String(normalized.prefix(maxSourceCharacters)) : normalized
        let lines = boundedInput.components(separatedBy: "\n")
        let referenceScan = scanReferenceDefinitions(in: lines)

        let result = parseBlockLines(
            lines,
            referenceLinks: referenceScan.referenceLinks,
            definitionLineIndices: referenceScan.definitionLineIndices,
            depth: 0,
            maxBlockCount: maxBlocks,
            initiallyTruncated: initiallyTruncated
        )
        let blocks = result.parsedBlocks.map(\.block)
        let sanitizedMarkdown = result.parsedBlocks
            .map(\.sanitizedMarkdown)
            .filter { !$0.isEmpty }
            .joined(separator: "\n\n")

        return DashboardNoteDocument(
            blocks: blocks,
            sanitizedMarkdown: sanitizedMarkdown,
            isTruncated: result.isTruncated
        )
    }

    internal static func parseBlockLines(
        _ lines: [String],
        referenceLinks: [String: NoteReferenceLinkTarget],
        definitionLineIndices: Set<Int>,
        depth: Int,
        maxBlockCount: Int,
        initiallyTruncated: Bool = false
    ) -> NoteBlockParseResult {
        var state = NoteBlockParseState(
            lines: lines,
            referenceLinks: referenceLinks,
            definitionLineIndices: definitionLineIndices,
            depth: depth,
            maxBlockCount: max(1, maxBlockCount),
            isTruncated: initiallyTruncated
        )

        while state.lineIndex < state.lines.count {
            if state.parsedBlocks.count >= state.maxBlockCount {
                state.isTruncated = true
                break
            }
            stepBlockParser(&state)
        }

        return NoteBlockParseResult(
            parsedBlocks: state.parsedBlocks,
            isTruncated: state.isTruncated
        )
    }

    internal static func appendBlock(_ block: DashboardNoteBlock, into state: inout NoteBlockParseState) {
        let markdown = serializeBlock(block)
        guard !markdown.isEmpty else {
            return
        }
        state.parsedBlocks.append(NoteParsedBlock(block: block, sanitizedMarkdown: markdown))
    }

    private static func stepBlockParser(_ state: inout NoteBlockParseState) {
        let line = state.lines[state.lineIndex]
        if let suppressedTag = state.activeSuppressedTag {
            consumeSuppressedLine(line, suppressedTag: suppressedTag, state: &state)
            return
        }

        if state.definitionLineIndices.contains(state.lineIndex) {
            _ = stripDangerousContainerTags(
                from: line,
                enteringSuppressedTag: &state.activeSuppressedTag
            )
            state.lineIndex += 1
            return
        }

        if let opening = parseCodeFenceOpening(from: line) {
            let result = parseFencedCodeBlock(lines: state.lines, startIndex: state.lineIndex, opening: opening)
            if let parsedBlock = result.parsedBlock {
                state.parsedBlocks.append(parsedBlock)
            }
            state.isTruncated = state.isTruncated || result.wasTruncated
            state.lineIndex = result.nextIndex
            return
        }

        if isBlockQuoteLine(line) {
            parseBlockQuote(state: &state)
            return
        }

        if line.trimmingCharacters(in: .whitespaces).isEmpty {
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
            if !cleanRemainder.isEmpty && !state.definitionLineIndices.contains(state.lineIndex) {
                parseSingleNonCodeSegment(cleanRemainder, state: &state)
            }
        }
        state.lineIndex += 1
    }

    private static func parseNonCodeBlock(
        strippedLine: String,
        cleanTrimmed: String,
        state: inout NoteBlockParseState
    ) {
        if isThematicBreak(strippedLine) {
            appendBlock(.thematicBreak, into: &state)
            state.lineIndex += 1
            return
        }
        if let heading = parseHeading(from: cleanTrimmed, referenceLinks: state.referenceLinks) {
            appendBlock(heading, into: &state)
            state.lineIndex += 1
            return
        }
        if canStartTable(lines: state.lines, at: state.lineIndex, strippedHeader: strippedLine) {
            parseTable(strippedHeader: strippedLine, state: &state)
            return
        }
        if parseUnorderedMarkerDetails(from: strippedLine) != nil {
            parseUnorderedList(initialStripped: strippedLine, state: &state)
            return
        }
        if parseOrderedMarkerDetails(from: strippedLine) != nil {
            parseOrderedList(initialStripped: strippedLine, state: &state)
            return
        }
        parseParagraph(initialStripped: strippedLine, state: &state)
    }

    private static func parseSingleNonCodeSegment(
        _ line: String,
        state: inout NoteBlockParseState
    ) {
        if let heading = parseHeading(from: line, referenceLinks: state.referenceLinks) {
            appendBlock(heading, into: &state)
            return
        }
        let inlines = parseInlines(line, referenceLinks: state.referenceLinks)
        if !inlines.isEmpty {
            appendBlock(.paragraph(inlines), into: &state)
        }
    }

    private static func parseFencedCodeBlock(
        lines: [String],
        startIndex: Int,
        opening: NoteCodeFenceOpening
    ) -> NoteFencedCodeResult {
        var codeLines: [String] = []
        var index = startIndex + 1
        var wasTruncated = false

        while index < lines.count {
            let candidate = lines[index]
            if isCodeFenceClosing(candidate, opening: opening) {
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
        let parsedBlock: NoteParsedBlock?
        if joined.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            parsedBlock = nil
        } else {
            parsedBlock = NoteParsedBlock(
                block: .codeBlock(joined),
                sanitizedMarkdown: serializeCodeBlock(joined, languageHint: opening.languageHint)
            )
        }
        return NoteFencedCodeResult(parsedBlock: parsedBlock, nextIndex: index, wasTruncated: wasTruncated)
    }
}

extension DashboardNoteMarkdownParser {
    internal static func parseHeading(
        from trimmedLine: String,
        referenceLinks: [String: NoteReferenceLinkTarget] = [:]
    ) -> DashboardNoteBlock? {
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
        let inlines = parseInlines(rawContent, referenceLinks: referenceLinks)
        guard !inlines.isEmpty else {
            return nil
        }
        return .heading(level: min(hashCount, 6), inlines: inlines)
    }

    internal static func parseParagraph(initialStripped: String, state: inout NoteBlockParseState) {
        var collectedLines: [String] = []
        var index = state.lineIndex

        while index < state.lines.count {
            let isFirstLine = index == state.lineIndex
            let rawLine = state.lines[index]
            if !isFirstLine && endsParagraphBeforeLine(rawLine, index: index, state: state) {
                break
            }
            let stripped =
                isFirstLine
                ? initialStripped
                : stripDangerousContainerTags(
                    from: rawLine,
                    enteringSuppressedTag: &state.activeSuppressedTag
                )
            let trimmed = stripped.trimmingCharacters(in: .whitespaces)
            let startsNextBlock =
                !isFirstLine
                && startsDifferentBlock(
                    lines: state.lines,
                    at: index,
                    stripped: stripped,
                    trimmed: trimmed,
                    referenceLinks: state.referenceLinks
                )
            if startsNextBlock {
                break
            }
            if !trimmed.isEmpty {
                collectedLines.append(trimmed)
            }
            index += 1
            if state.activeSuppressedTag != nil {
                break
            }
        }
        state.lineIndex = index
        let inlines = parseInlines(collectedLines.joined(separator: " "), referenceLinks: state.referenceLinks)
        if !inlines.isEmpty {
            appendBlock(.paragraph(inlines), into: &state)
        }
    }

    private static func endsParagraphBeforeLine(
        _ rawLine: String,
        index: Int,
        state: NoteBlockParseState
    ) -> Bool {
        rawLine.trimmingCharacters(in: .whitespaces).isEmpty
            || parseCodeFenceOpening(from: rawLine) != nil
            || state.definitionLineIndices.contains(index)
    }

    private static func startsDifferentBlock(
        lines: [String],
        at index: Int,
        stripped: String,
        trimmed: String,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> Bool {
        isThematicBreak(stripped)
            || isBlockQuoteLine(stripped)
            || parseHeading(from: trimmed, referenceLinks: referenceLinks) != nil
            || canStartTable(lines: lines, at: index, strippedHeader: stripped)
            || parseUnorderedMarkerDetails(from: stripped) != nil
            || parseOrderedMarkerDetails(from: stripped) != nil
    }
}
