// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardNoteMarkdownParser {
    internal static func serializeSanitizedMarkdown(blocks: [DashboardNoteBlock]) -> String {
        blocks
            .map { serializeBlock($0, codeLanguageHint: nil) }
            .filter { !$0.isEmpty }
            .joined(separator: "\n\n")
    }

    internal static func serializeBlock(
        _ block: DashboardNoteBlock,
        codeLanguageHint: String? = nil
    ) -> String {
        switch block {
        case .heading(let level, let inlines):
            let clampedLevel = max(1, min(level, 6))
            let hashes = String(repeating: "#", count: clampedLevel)
            let content = serializeInlines(inlines)
            return content.isEmpty ? "" : "\(hashes) \(content)"
        case .paragraph(let inlines):
            return serializeInlines(inlines)
        case .unorderedList(let items):
            return
                items
                .map { "- \(serializeInlines($0))" }
                .joined(separator: "\n")
        case .structuredList(let items):
            return serializeStructuredList(items)
        case .orderedList(let items):
            return serializeOrderedList(items)
        case .codeBlock(let code):
            return serializeCodeBlock(code, languageHint: codeLanguageHint)
        case .blockQuote(let children):
            return serializeBlockQuote(children)
        case .table(let table):
            return serializeTable(table)
        case .thematicBreak:
            return "---"
        }
    }

    internal static func serializeCodeBlock(_ code: String, languageHint: String?) -> String {
        let fenceLength = max(3, longestRun(of: "`", in: code) + 1)
        let fence = String(repeating: "`", count: fenceLength)
        let sanitizedHint = sanitizedCodeLanguageHint(languageHint) ?? ""
        return "\(fence)\(sanitizedHint)\n\(code)\n\(fence)"
    }

    internal static func sanitizedCodeLanguageHint(_ rawHint: String?) -> String? {
        guard let rawHint else {
            return nil
        }
        let firstToken =
            rawHint
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .split(whereSeparator: \.isWhitespace)
            .first
            .map(String.init) ?? ""
        guard !firstToken.isEmpty else {
            return nil
        }
        let lowered = firstToken.lowercased()
        if lowered == "math" || lowered == "latex" || lowered == "tex" {
            return nil
        }
        let filtered = firstToken.filter { character in
            character.isASCII && (character.isLetter || character.isNumber || "-_+#.".contains(character))
        }
        return filtered.isEmpty ? nil : filtered
    }

    private static func serializeStructuredList(_ items: [DashboardNoteListItem]) -> String {
        items.map { item in
            let prefix: String
            switch item.isChecked {
            case true?:
                prefix = "- [x] "
            case false?:
                prefix = "- [ ] "
            case nil:
                prefix = "- "
            }
            let firstLine = prefix + serializeInlines(item.inlines)
            guard !item.children.isEmpty else {
                return firstLine
            }
            let nested = serializeChildBlocks(item.children, indent: "  ")
            return "\(firstLine)\n\(nested)"
        }.joined(separator: "\n")
    }

    private static func serializeOrderedList(_ items: [DashboardNoteOrderedListItem]) -> String {
        items.map { item in
            let marker = "\(item.number). "
            let firstLine = marker + serializeInlines(item.inlines)
            guard !item.children.isEmpty else {
                return firstLine
            }
            let indent = String(repeating: " ", count: marker.count)
            let nested = serializeChildBlocks(item.children, indent: indent)
            return "\(firstLine)\n\(nested)"
        }.joined(separator: "\n")
    }

    private static func serializeChildBlocks(_ children: [DashboardNoteBlock], indent: String) -> String {
        let body = serializeSanitizedMarkdown(blocks: children)
        return
            body
            .components(separatedBy: "\n")
            .map { $0.isEmpty ? "" : indent + $0 }
            .joined(separator: "\n")
    }

    private static func serializeBlockQuote(_ children: [DashboardNoteBlock]) -> String {
        let body = serializeSanitizedMarkdown(blocks: children)
        guard !body.isEmpty else {
            return ""
        }
        return
            body
            .components(separatedBy: "\n")
            .map { $0.isEmpty ? ">" : "> \($0)" }
            .joined(separator: "\n")
    }

    private static func serializeTable(_ table: DashboardNoteTable) -> String {
        let columnCount = max(table.headers.count, table.alignments.count)
        guard columnCount > 0 else {
            return ""
        }
        let normalizedHeaders = normalizeCells(table.headers, columnCount: columnCount)
        let normalizedAlignments: [DashboardNoteTableColumnAlignment] = (0..<columnCount).map { index in
            index < table.alignments.count ? table.alignments[index] : .unspecified
        }

        let headerLine =
            normalizedHeaders
            .map { serializeInlines($0, inTableCell: true) }
            .joined(separator: " | ")
        let delimiterLine =
            normalizedAlignments
            .map(tableDelimiterToken(for:))
            .joined(separator: " | ")
        var lines: [String] = ["| \(headerLine) |", "| \(delimiterLine) |"]

        for row in table.rows {
            let normalizedRow = normalizeCells(row, columnCount: columnCount)
            let renderedRow =
                normalizedRow
                .map { serializeInlines($0, inTableCell: true) }
                .joined(separator: " | ")
            lines.append("| \(renderedRow) |")
        }
        return lines.joined(separator: "\n")
    }

    private static func normalizeCells(
        _ cells: [[DashboardNoteInline]],
        columnCount: Int
    ) -> [[DashboardNoteInline]] {
        if cells.count == columnCount {
            return cells
        }
        if cells.count > columnCount {
            return Array(cells.prefix(columnCount))
        }
        return cells + Array(repeating: [], count: columnCount - cells.count)
    }

    private static func tableDelimiterToken(for alignment: DashboardNoteTableColumnAlignment) -> String {
        switch alignment {
        case .unspecified:
            return "---"
        case .leading:
            return ":---"
        case .center:
            return ":---:"
        case .trailing:
            return "---:"
        }
    }

    internal static func serializeInlines(
        _ inlines: [DashboardNoteInline],
        inTableCell: Bool = false
    ) -> String {
        inlines.map { serializeInline($0, inTableCell: inTableCell) }.joined()
    }

    private static func serializeInline(
        _ inline: DashboardNoteInline,
        inTableCell: Bool
    ) -> String {
        switch inline {
        case .text(let value):
            return escapeMarkdownText(value, inTableCell: inTableCell)
        case .strong(let value):
            return "**\(escapeMarkdownText(value, inTableCell: inTableCell))**"
        case .emphasis(let value):
            return "*\(escapeMarkdownText(value, inTableCell: inTableCell))*"
        case .strongEmphasis(let value):
            return "***\(escapeMarkdownText(value, inTableCell: inTableCell))***"
        case .strikethrough(let value):
            return "~~\(escapeMarkdownText(value, inTableCell: inTableCell))~~"
        case .code(let value):
            return serializeInlineCode(value, inTableCell: inTableCell)
        case .link(let label, let url):
            let escapedLabel = escapeMarkdownText(label, inTableCell: inTableCell)
            guard let validated = DashboardNoteURLValidator.validate(url) else {
                return escapedLabel
            }
            let destination = escapeLinkDestination(validated.absoluteString, inTableCell: inTableCell)
            return "[\(escapedLabel)](<\(destination)>)"
        }
    }

    private static func serializeInlineCode(_ value: String, inTableCell: Bool) -> String {
        let adjusted = inTableCell ? value.replacingOccurrences(of: "|", with: "\\|") : value
        let tickCount = max(1, longestRun(of: "`", in: adjusted) + 1)
        let fence = String(repeating: "`", count: tickCount)
        let needsPadding =
            adjusted.hasPrefix("`") || adjusted.hasSuffix("`")
            || (adjusted.hasPrefix(" ") && adjusted.hasSuffix(" ") && adjusted.contains { $0 != " " })
        return needsPadding ? "\(fence) \(adjusted) \(fence)" : "\(fence)\(adjusted)\(fence)"
    }

    private static func escapeMarkdownText(_ text: String, inTableCell: Bool) -> String {
        var output = ""
        output.reserveCapacity(text.count)
        for character in text {
            switch character {
            case "\\", "`", "*", "_", "~", "[", "]", "<", ">", "!", "|":
                output.append("\\")
                output.append(character)
            case "#" where output.isEmpty:
                output.append("\\#")
            case "\n" where inTableCell:
                output.append(" ")
            default:
                output.append(character)
            }
        }
        return output
    }

    private static func escapeLinkDestination(_ destination: String, inTableCell: Bool) -> String {
        var escaped =
            destination
            .replacingOccurrences(of: "<", with: "%3C")
            .replacingOccurrences(of: ">", with: "%3E")
        if inTableCell {
            escaped = escaped.replacingOccurrences(of: "|", with: "%7C")
        }
        return escaped
    }

    private static func longestRun(of target: Character, in text: String) -> Int {
        var longest = 0
        var current = 0
        for character in text {
            if character == target {
                current += 1
                if current > longest {
                    longest = current
                }
            } else {
                current = 0
            }
        }
        return longest
    }
}
