// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardNoteMarkdownParser {
    internal static func parseBlockQuote(state: inout NoteBlockParseState) {
        var innerLines: [String] = []
        var index = state.lineIndex
        while index < state.lines.count, isBlockQuoteLine(state.lines[index]) {
            innerLines.append(stripBlockQuotePrefix(from: state.lines[index]))
            index += 1
        }
        state.lineIndex = index

        guard state.depth < maxNestingDepth else {
            let inlines = parseInlines(innerLines.joined(separator: " "), referenceLinks: state.referenceLinks)
            if !inlines.isEmpty {
                appendBlock(.paragraph(inlines), into: &state)
            }
            return
        }

        let remainingBudget = max(1, state.maxBlockCount - state.parsedBlocks.count)
        let innerResult = parseBlockLines(
            innerLines,
            referenceLinks: state.referenceLinks,
            definitionLineIndices: [],
            depth: state.depth + 1,
            maxBlockCount: remainingBudget
        )
        state.isTruncated = state.isTruncated || innerResult.isTruncated
        guard !innerResult.parsedBlocks.isEmpty else {
            return
        }
        let innerMarkdown = innerResult.parsedBlocks
            .map(\.sanitizedMarkdown)
            .filter { !$0.isEmpty }
            .joined(separator: "\n\n")
        let quotedMarkdown =
            innerMarkdown
            .components(separatedBy: "\n")
            .map { $0.isEmpty ? ">" : "> \($0)" }
            .joined(separator: "\n")
        state.parsedBlocks.append(
            NoteParsedBlock(
                block: .blockQuote(innerResult.parsedBlocks.map(\.block)),
                sanitizedMarkdown: quotedMarkdown
            )
        )
    }

    internal static func canStartTable(
        lines: [String],
        at index: Int,
        strippedHeader: String
    ) -> Bool {
        guard index + 1 < lines.count,
            strippedHeader.contains("|"),
            let alignments = parseTableDelimiterRow(lines[index + 1])
        else {
            return false
        }
        let headerCells = splitTableRowCells(strippedHeader)
        return !headerCells.isEmpty && headerCells.count == alignments.count
    }

    internal static func parseTable(strippedHeader: String, state: inout NoteBlockParseState) {
        guard let alignments = parseTableDelimiterRow(state.lines[state.lineIndex + 1]) else {
            state.lineIndex += 1
            return
        }
        let columnCount = alignments.count
        let parsedHeaders = splitTableRowCells(strippedHeader)
            .prefix(columnCount)
            .map { parseInlines($0, referenceLinks: state.referenceLinks) }
        let bodyRows = parseTableBodyRows(
            startIndex: state.lineIndex + 2,
            columnCount: columnCount,
            state: &state
        )

        let hasContent =
            parsedHeaders.contains { !$0.isEmpty }
            || bodyRows.contains { row in row.contains { !$0.isEmpty } }
        guard hasContent else {
            return
        }
        let table = DashboardNoteTable(alignments: alignments, headers: parsedHeaders, rows: bodyRows)
        appendBlock(.table(table), into: &state)
    }

    private static func parseTableBodyRows(
        startIndex: Int,
        columnCount: Int,
        state: inout NoteBlockParseState
    ) -> [[[DashboardNoteInline]]] {
        var bodyRows: [[[DashboardNoteInline]]] = []
        var index = startIndex

        while index < state.lines.count {
            let rawLine = state.lines[index]
            let rawTrimmed = rawLine.trimmingCharacters(in: .whitespaces)
            if rawTrimmed.isEmpty || parseCodeFenceOpening(from: rawLine) != nil {
                break
            }
            let stripped = stripDangerousContainerTags(
                from: rawLine,
                enteringSuppressedTag: &state.activeSuppressedTag
            )
            if state.activeSuppressedTag != nil {
                index += 1
                break
            }
            let trimmed = stripped.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty {
                index += 1
                continue
            }
            if isNonTableTerminator(stripped: stripped, trimmed: trimmed, referenceLinks: state.referenceLinks) {
                break
            }
            bodyRows.append(parseTableBodyRow(stripped, columnCount: columnCount, state: state))
            index += 1
        }
        state.lineIndex = index
        return bodyRows
    }

    private static func isNonTableTerminator(
        stripped: String,
        trimmed: String,
        referenceLinks: [String: NoteReferenceLinkTarget]
    ) -> Bool {
        !trimmed.contains("|")
            || isThematicBreak(stripped)
            || isBlockQuoteLine(stripped)
            || parseHeading(from: trimmed, referenceLinks: referenceLinks) != nil
    }

    private static func parseTableBodyRow(
        _ line: String,
        columnCount: Int,
        state: NoteBlockParseState
    ) -> [[DashboardNoteInline]] {
        let rawCells = splitTableRowCells(line)
        return (0..<columnCount).map { columnIndex in
            guard columnIndex < rawCells.count else {
                return []
            }
            return parseInlines(rawCells[columnIndex], referenceLinks: state.referenceLinks)
        }
    }

    internal static func parseUnorderedList(initialStripped: String, state: inout NoteBlockParseState) {
        guard let firstMarker = parseUnorderedMarkerDetails(from: initialStripped) else {
            state.lineIndex += 1
            return
        }
        let baseIndent = firstMarker.indent
        let startIndex = state.lineIndex
        var items: [DashboardNoteListItem] = []

        while let marker = nextUnorderedMarker(
            baseIndent: baseIndent,
            startIndex: startIndex,
            initialStripped: initialStripped,
            state: &state
        ) {
            state.lineIndex += 1
            let inlines = parseInlines(marker.content, referenceLinks: state.referenceLinks)
            let children =
                state.activeSuppressedTag == nil
                ? parseIndentedListChildren(parentIndent: baseIndent, state: &state)
                : []
            if !inlines.isEmpty || !children.isEmpty {
                items.append(
                    DashboardNoteListItem(inlines: inlines, isChecked: marker.isChecked, children: children)
                )
            }
            if state.activeSuppressedTag != nil {
                break
            }
        }

        guard !items.isEmpty else {
            return
        }
        if items.allSatisfy({ $0.isChecked == nil && $0.children.isEmpty }) {
            appendBlock(.unorderedList(items.map(\.inlines)), into: &state)
        } else {
            appendBlock(.structuredList(items), into: &state)
        }
    }

    private static func nextUnorderedMarker(
        baseIndent: Int,
        startIndex: Int,
        initialStripped: String,
        state: inout NoteBlockParseState
    ) -> NoteUnorderedMarker? {
        guard
            let stripped = prepareListLine(
                startIndex: startIndex,
                initialStripped: initialStripped,
                state: &state
            )
        else {
            return nil
        }
        guard let marker = parseUnorderedMarkerDetails(from: stripped),
            marker.indent == baseIndent
        else {
            if state.activeSuppressedTag != nil { state.lineIndex += 1 }
            return nil
        }
        return marker
    }

    internal static func parseOrderedList(initialStripped: String, state: inout NoteBlockParseState) {
        guard let firstMarker = parseOrderedMarkerDetails(from: initialStripped) else {
            state.lineIndex += 1
            return
        }
        let baseIndent = firstMarker.indent
        let startIndex = state.lineIndex
        var items: [DashboardNoteOrderedListItem] = []

        while let marker = nextOrderedMarker(
            baseIndent: baseIndent,
            startIndex: startIndex,
            initialStripped: initialStripped,
            state: &state
        ) {
            state.lineIndex += 1
            let inlines = parseInlines(marker.content, referenceLinks: state.referenceLinks)
            let children =
                state.activeSuppressedTag == nil
                ? parseIndentedListChildren(parentIndent: baseIndent, state: &state)
                : []
            if !inlines.isEmpty || !children.isEmpty {
                items.append(
                    DashboardNoteOrderedListItem(number: marker.number, inlines: inlines, children: children)
                )
            }
            if state.activeSuppressedTag != nil { break }
        }

        if !items.isEmpty {
            appendBlock(.orderedList(items), into: &state)
        }
    }

    private static func nextOrderedMarker(
        baseIndent: Int,
        startIndex: Int,
        initialStripped: String,
        state: inout NoteBlockParseState
    ) -> NoteOrderedMarker? {
        guard
            let stripped = prepareListLine(
                startIndex: startIndex,
                initialStripped: initialStripped,
                state: &state
            )
        else {
            return nil
        }
        guard let marker = parseOrderedMarkerDetails(from: stripped),
            marker.indent == baseIndent
        else {
            if state.activeSuppressedTag != nil { state.lineIndex += 1 }
            return nil
        }
        return marker
    }

    private static func prepareListLine(
        startIndex: Int,
        initialStripped: String,
        state: inout NoteBlockParseState
    ) -> String? {
        guard state.lineIndex < state.lines.count else {
            return nil
        }
        let isFirstLine = state.lineIndex == startIndex
        if !isFirstLine && state.definitionLineIndices.contains(state.lineIndex) {
            return nil
        }
        return isFirstLine
            ? initialStripped
            : stripDangerousContainerTags(
                from: state.lines[state.lineIndex],
                enteringSuppressedTag: &state.activeSuppressedTag
            )
    }

    private static func parseIndentedListChildren(
        parentIndent: Int,
        state: inout NoteBlockParseState
    ) -> [DashboardNoteBlock] {
        var collected: [String] = []
        while state.lineIndex < state.lines.count {
            let candidate = state.lines[state.lineIndex]
            let trimmed = candidate.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty {
                let nextIndex = state.lineIndex + 1
                let continuesIndented =
                    nextIndex < state.lines.count
                    && !state.lines[nextIndex].trimmingCharacters(in: .whitespaces).isEmpty
                    && leadingIndent(of: state.lines[nextIndex]) > parentIndent
                if continuesIndented {
                    collected.append("")
                    state.lineIndex += 1
                    continue
                }
                break
            }
            guard leadingIndent(of: candidate) > parentIndent else {
                break
            }
            collected.append(candidate)
            state.lineIndex += 1
        }
        guard !collected.isEmpty, state.depth < maxNestingDepth else {
            return []
        }
        let dedented = dedentLines(collected)
        let remainingBudget = max(1, state.maxBlockCount - state.parsedBlocks.count)
        let childResult = parseBlockLines(
            dedented,
            referenceLinks: state.referenceLinks,
            definitionLineIndices: [],
            depth: state.depth + 1,
            maxBlockCount: remainingBudget
        )
        state.isTruncated = state.isTruncated || childResult.isTruncated
        return childResult.parsedBlocks.map(\.block)
    }
}
