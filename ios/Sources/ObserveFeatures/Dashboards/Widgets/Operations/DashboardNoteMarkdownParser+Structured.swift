// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct NoteCodeFenceOpening: Sendable {
    let character: Character
    let count: Int
    let languageHint: String?
}

internal struct NoteUnorderedMarker: Sendable {
    let indent: Int
    let isChecked: Bool?
    let content: String
}

internal struct NoteOrderedMarker: Sendable {
    let indent: Int
    let number: Int
    let content: String
}

internal struct NoteReferenceScanResult: Sendable {
    let referenceLinks: [String: NoteReferenceLinkTarget]
    let definitionLineIndices: Set<Int>
}

extension DashboardNoteMarkdownParser {
    internal static let maxNestingDepth = 6

    internal static func scanReferenceDefinitions(in lines: [String]) -> NoteReferenceScanResult {
        var referenceLinks: [String: NoteReferenceLinkTarget] = [:]
        var definitionLineIndices: Set<Int> = []
        var activeFence: NoteCodeFenceOpening?

        for (index, line) in lines.enumerated() {
            if let fence = activeFence {
                if isCodeFenceClosing(line, opening: fence) {
                    activeFence = nil
                }
                continue
            }
            if let opening = parseCodeFenceOpening(from: line) {
                activeFence = opening
                continue
            }
            if let definition = parseReferenceDefinition(from: line) {
                definitionLineIndices.insert(index)
                if referenceLinks[definition.key] == nil {
                    referenceLinks[definition.key] = definition.target
                }
            }
        }
        return NoteReferenceScanResult(
            referenceLinks: referenceLinks,
            definitionLineIndices: definitionLineIndices
        )
    }

    internal static func parseReferenceDefinition(
        from line: String
    ) -> (key: String, target: NoteReferenceLinkTarget)? {
        guard leadingIndent(of: line) <= 3 else {
            return nil
        }
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.hasPrefix("["),
            let closingBracket = trimmed.firstIndex(of: "]")
        else {
            return nil
        }
        let afterBracket = trimmed.index(after: closingBracket)
        guard afterBracket < trimmed.endIndex, trimmed[afterBracket] == ":" else {
            return nil
        }
        let rawLabel = String(trimmed[trimmed.index(after: trimmed.startIndex)..<closingBracket])
        let key = normalizedReferenceLabel(rawLabel)
        guard !key.isEmpty, !rawLabel.contains("[") else {
            return nil
        }
        let rawTarget = String(trimmed[trimmed.index(after: afterBracket)...])
            .trimmingCharacters(in: .whitespaces)
        guard !rawTarget.isEmpty else {
            return nil
        }
        let destination = extractLinkDestination(from: rawTarget)
        if let safeURL = DashboardNoteURLValidator.validatedExternalURL(from: destination) {
            return (key, .safe(safeURL))
        }
        return (key, .unsafe)
    }

    internal static func parseCodeFenceOpening(from line: String) -> NoteCodeFenceOpening? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard let first = trimmed.first, first == "`" || first == "~" else {
            return nil
        }
        var count = 0
        var cursor = trimmed.startIndex
        while cursor < trimmed.endIndex, trimmed[cursor] == first {
            count += 1
            cursor = trimmed.index(after: cursor)
        }
        guard count >= 3 else {
            return nil
        }
        let infoString = String(trimmed[cursor...]).trimmingCharacters(in: .whitespaces)
        if first == "`" && infoString.contains("`") {
            return nil
        }
        return NoteCodeFenceOpening(
            character: first,
            count: count,
            languageHint: sanitizedCodeLanguageHint(infoString)
        )
    }

    internal static func isCodeFenceClosing(_ line: String, opening: NoteCodeFenceOpening) -> Bool {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var count = 0
        for character in trimmed {
            if character == opening.character {
                count += 1
            } else {
                return false
            }
        }
        return count >= opening.count
    }

    internal static func isThematicBreak(_ line: String) -> Bool {
        guard leadingIndent(of: line) <= 3 else {
            return false
        }
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard let marker = trimmed.first, marker == "-" || marker == "*" || marker == "_" else {
            return false
        }
        var count = 0
        for character in trimmed {
            if character == marker {
                count += 1
            } else if !character.isWhitespace {
                return false
            }
        }
        return count >= 3
    }

    internal static func isBlockQuoteLine(_ line: String) -> Bool {
        guard leadingIndent(of: line) <= 3 else {
            return false
        }
        return line.trimmingCharacters(in: .whitespaces).hasPrefix(">")
    }

    internal static func stripBlockQuotePrefix(from line: String) -> String {
        let trimmedLeading = line.drop(while: { $0 == " " || $0 == "\t" })
        guard trimmedLeading.first == ">" else {
            return line
        }
        let afterMarker = trimmedLeading.dropFirst()
        if afterMarker.first == " " {
            return String(afterMarker.dropFirst())
        }
        return String(afterMarker)
    }

    internal static func leadingIndent(of line: String) -> Int {
        var indent = 0
        for character in line {
            if character == " " {
                indent += 1
            } else if character == "\t" {
                indent += 2
            } else {
                break
            }
        }
        return indent
    }

    internal static func parseUnorderedMarkerDetails(from line: String) -> NoteUnorderedMarker? {
        guard !isThematicBreak(line) else {
            return nil
        }
        let indent = leadingIndent(of: line)
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.count >= 2 else {
            return nil
        }
        let first = trimmed[trimmed.startIndex]
        let secondIndex = trimmed.index(after: trimmed.startIndex)
        let isBullet = first == "-" || first == "*" || first == "+"
        guard isBullet,
            trimmed[secondIndex] == " " || trimmed[secondIndex] == "\t"
        else {
            return nil
        }
        let rawContent = String(trimmed[trimmed.index(after: secondIndex)...])
            .trimmingCharacters(in: .whitespaces)
        let task = parseTaskCheckboxPrefix(from: rawContent)
        return NoteUnorderedMarker(indent: indent, isChecked: task.isChecked, content: task.content)
    }

    internal static func parseOrderedMarkerDetails(from line: String) -> NoteOrderedMarker? {
        let indent = leadingIndent(of: line)
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var cursor = trimmed.startIndex
        var digitCount = 0
        while cursor < trimmed.endIndex, trimmed[cursor].isNumber, digitCount < 9 {
            cursor = trimmed.index(after: cursor)
            digitCount += 1
        }
        guard digitCount > 0, cursor < trimmed.endIndex,
            trimmed[cursor] == "." || trimmed[cursor] == ")"
        else {
            return nil
        }
        let afterDelimiter = trimmed.index(after: cursor)
        guard afterDelimiter < trimmed.endIndex,
            trimmed[afterDelimiter] == " " || trimmed[afterDelimiter] == "\t",
            let number = Int(trimmed[..<cursor])
        else {
            return nil
        }
        let content = String(trimmed[trimmed.index(after: afterDelimiter)...])
            .trimmingCharacters(in: .whitespaces)
        return NoteOrderedMarker(indent: indent, number: number, content: content)
    }

    private static func parseTaskCheckboxPrefix(from text: String) -> (isChecked: Bool?, content: String) {
        if text == "[ ]" {
            return (false, "")
        }
        if text == "[x]" || text == "[X]" {
            return (true, "")
        }
        if text.hasPrefix("[ ] ") {
            return (false, String(text.dropFirst(4)).trimmingCharacters(in: .whitespaces))
        }
        if text.hasPrefix("[x] ") || text.hasPrefix("[X] ") {
            return (true, String(text.dropFirst(4)).trimmingCharacters(in: .whitespaces))
        }
        return (nil, text)
    }

    internal static func parseTableDelimiterRow(
        _ line: String
    ) -> [DashboardNoteTableColumnAlignment]? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        let hasTableMarker = trimmed.contains("|") || trimmed.hasPrefix(":") || trimmed.hasSuffix(":")
        guard trimmed.contains("-"), hasTableMarker else {
            return nil
        }
        let rawCells = splitTableRowCells(trimmed)
        guard !rawCells.isEmpty else {
            return nil
        }
        var alignments: [DashboardNoteTableColumnAlignment] = []
        for rawCell in rawCells {
            guard let alignment = parseTableDelimiterCell(rawCell) else {
                return nil
            }
            alignments.append(alignment)
        }
        return alignments
    }

    private static func parseTableDelimiterCell(_ rawCell: String) -> DashboardNoteTableColumnAlignment? {
        let cell = rawCell.trimmingCharacters(in: .whitespaces)
        guard !cell.isEmpty else {
            return nil
        }
        let hasLeadingColon = cell.hasPrefix(":")
        let hasTrailingColon = cell.hasSuffix(":")
        var core = cell[...]
        if hasLeadingColon {
            core = core.dropFirst()
        }
        if hasTrailingColon && !core.isEmpty {
            core = core.dropLast()
        }
        guard !core.isEmpty, core.allSatisfy({ $0 == "-" }) else {
            return nil
        }
        switch (hasLeadingColon, hasTrailingColon) {
        case (true, true):
            return .center
        case (true, false):
            return .leading
        case (false, true):
            return .trailing
        case (false, false):
            return .unspecified
        }
    }

    internal static func splitTableRowCells(_ line: String) -> [String] {
        var working = line.trimmingCharacters(in: .whitespaces)
        if working.hasPrefix("|") {
            working.removeFirst()
        }
        if working.hasSuffix("|") && !endsWithEscapedPipe(working) {
            working.removeLast()
        }

        var cells: [String] = []
        var buffer = ""
        var index = working.startIndex
        var inBackticks = false

        while index < working.endIndex {
            let character = working[index]
            if character == "\\" {
                let next = working.index(after: index)
                if next < working.endIndex, working[next] == "|" {
                    buffer.append("|")
                    index = working.index(after: next)
                    continue
                }
            }
            if character == "`" {
                inBackticks.toggle()
            }
            if character == "|" && !inBackticks {
                cells.append(buffer.trimmingCharacters(in: .whitespaces))
                buffer = ""
                index = working.index(after: index)
                continue
            }
            buffer.append(character)
            index = working.index(after: index)
        }
        cells.append(buffer.trimmingCharacters(in: .whitespaces))
        return cells
    }

    private static func endsWithEscapedPipe(_ text: String) -> Bool {
        guard text.hasSuffix("|") else {
            return false
        }
        var slashCount = 0
        var cursor = text.index(before: text.endIndex)
        while cursor > text.startIndex {
            cursor = text.index(before: cursor)
            if text[cursor] == "\\" {
                slashCount += 1
            } else {
                break
            }
        }
        return slashCount % 2 == 1
    }

    internal static func dedentLines(_ lines: [String]) -> [String] {
        let nonEmptyIndents =
            lines
            .filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
            .map(leadingIndent(of:))
        guard let minimumIndent = nonEmptyIndents.min(), minimumIndent > 0 else {
            return lines
        }
        return lines.map { line in
            removeLeadingColumns(minimumIndent, from: line)
        }
    }

    private static func removeLeadingColumns(_ count: Int, from line: String) -> String {
        var remaining = count
        var cursor = line.startIndex
        while cursor < line.endIndex && remaining > 0 {
            if line[cursor] == " " {
                remaining -= 1
                cursor = line.index(after: cursor)
            } else if line[cursor] == "\t" {
                remaining -= 2
                cursor = line.index(after: cursor)
            } else {
                break
            }
        }
        return String(line[cursor...])
    }
}
