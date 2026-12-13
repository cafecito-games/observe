// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Strict URL validator for untrusted dashboard `note` Markdown links.
///
/// Permits only `https://` URLs with a non-empty host and no embedded credentials or control
/// characters. Rejects `http://`, `javascript:`, `data:`, `file:`, `observe:`, `mailto:`, `tel:`,
/// protocol-relative, and relative URLs.
public enum DashboardNoteURLValidator: Sendable {
    /// Parses and validates a raw Markdown link destination string.
    public static func validatedExternalURL(from rawDestination: String) -> URL? {
        let trimmed = rawDestination.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !containsDisallowedURLScalar(trimmed) else {
            return nil
        }

        guard var components = URLComponents(string: trimmed) else {
            return nil
        }
        guard let scheme = components.scheme?.lowercased(), scheme == "https" else {
            return nil
        }
        guard let host = components.host?.trimmingCharacters(in: .whitespacesAndNewlines), !host.isEmpty else {
            return nil
        }
        guard components.user == nil, components.password == nil else {
            return nil
        }

        components.scheme = "https"
        return components.url
    }

    /// Re-validates an already-constructed `URL` before handing it to an external opener.
    public static func validate(_ url: URL) -> URL? {
        validatedExternalURL(from: url.absoluteString)
    }

    private static func containsDisallowedURLScalar(_ text: String) -> Bool {
        for scalar in text.unicodeScalars {
            if scalar.value < 0x20 || scalar.value == 0x7F || CharacterSet.whitespacesAndNewlines.contains(scalar) {
                return true
            }
        }
        return false
    }
}

/// Inline run inside a parsed dashboard `note` Markdown block.
public enum DashboardNoteInline: Sendable, Hashable {
    case text(String)
    case strong(String)
    case emphasis(String)
    case strongEmphasis(String)
    case strikethrough(String)
    case code(String)
    case link(label: String, url: URL)

    /// Plain readable text for accessibility and fallback extraction.
    public var plainText: String {
        switch self {
        case .text(let value),
            .strong(let value),
            .emphasis(let value),
            .strongEmphasis(let value),
            .strikethrough(let value),
            .code(let value),
            .link(let value, _):
            return value
        }
    }
}

/// Horizontal column alignment parsed from a GitHub-Flavored Markdown table delimiter row.
public enum DashboardNoteTableColumnAlignment: String, Sendable, Hashable {
    case unspecified
    case leading
    case center
    case trailing
}

/// Structured GitHub-Flavored Markdown pipe table inside a dashboard `note` widget.
public struct DashboardNoteTable: Sendable, Hashable {
    public let alignments: [DashboardNoteTableColumnAlignment]
    public let headers: [[DashboardNoteInline]]
    public let rows: [[[DashboardNoteInline]]]

    public init(
        alignments: [DashboardNoteTableColumnAlignment],
        headers: [[DashboardNoteInline]],
        rows: [[[DashboardNoteInline]]]
    ) {
        self.alignments = alignments
        self.headers = headers
        self.rows = rows
    }
}

/// Single item inside a structured (nested or read-only task) unordered Markdown list.
public struct DashboardNoteListItem: Sendable, Hashable {
    public let inlines: [DashboardNoteInline]
    public let isChecked: Bool?
    public let children: [DashboardNoteBlock]

    public init(
        inlines: [DashboardNoteInline],
        isChecked: Bool? = nil,
        children: [DashboardNoteBlock] = []
    ) {
        self.inlines = inlines
        self.isChecked = isChecked
        self.children = children
    }
}

/// Single numbered item inside an ordered Markdown list.
public struct DashboardNoteOrderedListItem: Sendable, Hashable {
    public let number: Int
    public let inlines: [DashboardNoteInline]
    public let children: [DashboardNoteBlock]

    public init(
        number: Int,
        inlines: [DashboardNoteInline],
        children: [DashboardNoteBlock] = []
    ) {
        self.number = number
        self.inlines = inlines
        self.children = children
    }
}

/// Block-level AST node inside a parsed dashboard `note` Markdown document.
public enum DashboardNoteBlock: Sendable, Hashable {
    case heading(level: Int, inlines: [DashboardNoteInline])
    case paragraph([DashboardNoteInline])
    case unorderedList([[DashboardNoteInline]])
    case structuredList([DashboardNoteListItem])
    case orderedList([DashboardNoteOrderedListItem])
    case codeBlock(String)
    case blockQuote([DashboardNoteBlock])
    case table(DashboardNoteTable)
    case thematicBreak
}

/// Bounded, sanitized Markdown document parsed from a `note` widget's untrusted `markdown` string.
public struct DashboardNoteDocument: Sendable, Hashable {
    public let blocks: [DashboardNoteBlock]
    public let sanitizedMarkdown: String
    public let isTruncated: Bool

    public var isEmpty: Bool {
        blocks.isEmpty || sanitizedMarkdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Every validated external `https` URL present across all blocks in document order.
    public var validatedLinks: [URL] {
        var urls: [URL] = []
        appendLinks(from: blocks, to: &urls)
        return urls
    }

    /// Concise plain-text summary suitable for VoiceOver card accessibility values.
    public var accessibilitySummary: String {
        if isEmpty {
            return "Empty note"
        }
        let segments = blocks.compactMap(Self.plainText(for:))
        let joined = Self.joinSummarySegments(segments)
        if joined.count > 280 {
            return String(joined.prefix(279)) + "…"
        }
        return joined.isEmpty ? "Empty note" : joined
    }

    public init(
        blocks: [DashboardNoteBlock],
        sanitizedMarkdown: String? = nil,
        isTruncated: Bool = false
    ) {
        self.blocks = blocks
        self.sanitizedMarkdown =
            sanitizedMarkdown ?? DashboardNoteMarkdownParser.serializeSanitizedMarkdown(blocks: blocks)
        self.isTruncated = isTruncated
    }

    private func appendLinks(from blocks: [DashboardNoteBlock], to urls: inout [URL]) {
        for block in blocks {
            appendLinks(from: block, to: &urls)
        }
    }

    private func appendLinks(from block: DashboardNoteBlock, to urls: inout [URL]) {
        switch block {
        case .heading(_, let inlines), .paragraph(let inlines):
            appendLinks(from: inlines, to: &urls)
        case .unorderedList(let items):
            items.forEach { appendLinks(from: $0, to: &urls) }
        case .structuredList(let items):
            appendStructuredListLinks(from: items, to: &urls)
        case .orderedList(let items):
            appendOrderedListLinks(from: items, to: &urls)
        case .blockQuote(let children):
            appendLinks(from: children, to: &urls)
        case .table(let table):
            appendTableLinks(from: table, to: &urls)
        case .codeBlock, .thematicBreak:
            break
        }
    }

    private func appendStructuredListLinks(from items: [DashboardNoteListItem], to urls: inout [URL]) {
        for item in items {
            appendLinks(from: item.inlines, to: &urls)
            appendLinks(from: item.children, to: &urls)
        }
    }

    private func appendOrderedListLinks(from items: [DashboardNoteOrderedListItem], to urls: inout [URL]) {
        for item in items {
            appendLinks(from: item.inlines, to: &urls)
            appendLinks(from: item.children, to: &urls)
        }
    }

    private func appendTableLinks(from table: DashboardNoteTable, to urls: inout [URL]) {
        for cell in table.headers {
            appendLinks(from: cell, to: &urls)
        }
        for row in table.rows {
            for cell in row {
                appendLinks(from: cell, to: &urls)
            }
        }
    }

    private func appendLinks(from inlines: [DashboardNoteInline], to urls: inout [URL]) {
        for inline in inlines {
            if case .link(_, let url) = inline {
                urls.append(url)
            }
        }
    }

    private static func joinSummarySegments(_ segments: [String]) -> String {
        var result = ""
        for segment in segments where !segment.isEmpty {
            if result.isEmpty {
                result = segment
            } else if let last = result.last, ".!?".contains(last) {
                result.append(" ")
                result.append(segment)
            } else {
                result.append(". ")
                result.append(segment)
            }
        }
        return result
    }

    private static func plainText(for block: DashboardNoteBlock) -> String? {
        switch block {
        case .heading(_, let inlines), .paragraph(let inlines):
            return plainText(for: inlines)
        case .unorderedList(let items):
            let texts = items.compactMap { plainText(for: $0) }
            return texts.isEmpty ? nil : texts.joined(separator: "; ")
        case .structuredList(let items):
            let texts = items.compactMap(plainText(for:))
            return texts.isEmpty ? nil : texts.joined(separator: "; ")
        case .orderedList(let items):
            let texts = items.compactMap(plainText(for:))
            return texts.isEmpty ? nil : texts.joined(separator: "; ")
        case .blockQuote(let children):
            let texts = children.compactMap(plainText(for:))
            return texts.isEmpty ? nil : joinSummarySegments(texts)
        case .table(let table):
            return plainText(for: table)
        case .codeBlock(let code):
            let trimmed = code.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : "Code: \(trimmed)"
        case .thematicBreak:
            return nil
        }
    }

    private static func plainText(for item: DashboardNoteListItem) -> String? {
        let prefix: String
        switch item.isChecked {
        case true?:
            prefix = "Checked: "
        case false?:
            prefix = "Unchecked: "
        case nil:
            prefix = ""
        }
        var parts: [String] = []
        if let label = plainText(for: item.inlines) {
            parts.append(prefix + label)
        } else if !prefix.isEmpty {
            parts.append(prefix.trimmingCharacters(in: .whitespaces))
        }
        parts.append(contentsOf: item.children.compactMap(plainText(for:)))
        return parts.isEmpty ? nil : parts.joined(separator: "; ")
    }

    private static func plainText(for item: DashboardNoteOrderedListItem) -> String? {
        var parts: [String] = []
        if let label = plainText(for: item.inlines) {
            parts.append(label)
        }
        parts.append(contentsOf: item.children.compactMap(plainText(for:)))
        return parts.isEmpty ? nil : parts.joined(separator: "; ")
    }

    private static func plainText(for table: DashboardNoteTable) -> String? {
        var rowTexts: [String] = []
        let headerText = table.headers.compactMap { plainText(for: $0) }.joined(separator: ", ")
        if !headerText.isEmpty {
            rowTexts.append(headerText)
        }
        for row in table.rows {
            let cellText = row.compactMap { plainText(for: $0) }.joined(separator: ", ")
            if !cellText.isEmpty {
                rowTexts.append(cellText)
            }
        }
        return rowTexts.isEmpty ? nil : rowTexts.joined(separator: "; ")
    }

    private static func plainText(for inlines: [DashboardNoteInline]) -> String? {
        let joined = inlines.map(\.plainText).joined()
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return joined.isEmpty ? nil : joined
    }
}
