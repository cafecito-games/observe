// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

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
    case code(String)
    case link(label: String, url: URL)

    /// Plain readable text for accessibility and fallback extraction.
    public var plainText: String {
        switch self {
        case .text(let value),
            .strong(let value),
            .emphasis(let value),
            .strongEmphasis(let value),
            .code(let value),
            .link(let value, _):
            return value
        }
    }
}

/// Single numbered item inside an ordered Markdown list.
public struct DashboardNoteOrderedListItem: Sendable, Hashable {
    public let number: Int
    public let inlines: [DashboardNoteInline]

    public init(number: Int, inlines: [DashboardNoteInline]) {
        self.number = number
        self.inlines = inlines
    }
}

/// Block-level AST node inside a parsed dashboard `note` Markdown document.
public enum DashboardNoteBlock: Sendable, Hashable {
    case heading(level: Int, inlines: [DashboardNoteInline])
    case paragraph([DashboardNoteInline])
    case unorderedList([[DashboardNoteInline]])
    case orderedList([DashboardNoteOrderedListItem])
    case codeBlock(String)
}

/// Bounded, sanitized Markdown document parsed from a `note` widget's untrusted `markdown` string.
public struct DashboardNoteDocument: Sendable, Hashable {
    public let blocks: [DashboardNoteBlock]
    public let isTruncated: Bool

    public var isEmpty: Bool {
        blocks.isEmpty
    }

    /// Every validated external `https` URL present across all blocks in document order.
    public var validatedLinks: [URL] {
        var urls: [URL] = []
        for block in blocks {
            switch block {
            case .heading(_, let inlines), .paragraph(let inlines):
                appendLinks(from: inlines, to: &urls)
            case .unorderedList(let items):
                for item in items {
                    appendLinks(from: item, to: &urls)
                }
            case .orderedList(let items):
                for item in items {
                    appendLinks(from: item.inlines, to: &urls)
                }
            case .codeBlock:
                break
            }
        }
        return urls
    }

    /// Concise plain-text summary suitable for VoiceOver card accessibility values.
    public var accessibilitySummary: String {
        if blocks.isEmpty {
            return "Empty note"
        }
        let segments = blocks.compactMap(Self.plainText(for:))
        let joined = segments.joined(separator: ". ")
        if joined.count > 280 {
            return String(joined.prefix(279)) + "…"
        }
        return joined.isEmpty ? "Empty note" : joined
    }

    public init(blocks: [DashboardNoteBlock], isTruncated: Bool = false) {
        self.blocks = blocks
        self.isTruncated = isTruncated
    }

    private func appendLinks(from inlines: [DashboardNoteInline], to urls: inout [URL]) {
        for inline in inlines {
            if case .link(_, let url) = inline {
                urls.append(url)
            }
        }
    }

    private static func plainText(for block: DashboardNoteBlock) -> String? {
        switch block {
        case .heading(_, let inlines), .paragraph(let inlines):
            return plainText(for: inlines)
        case .unorderedList(let items):
            let texts = items.compactMap { plainText(for: $0) }
            return texts.isEmpty ? nil : texts.joined(separator: "; ")
        case .orderedList(let items):
            let texts = items.compactMap { plainText(for: $0.inlines) }
            return texts.isEmpty ? nil : texts.joined(separator: "; ")
        case .codeBlock(let code):
            let trimmed = code.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : "Code: \(trimmed)"
        }
    }

    private static func plainText(for inlines: [DashboardNoteInline]) -> String? {
        let joined = inlines.map(\.plainText).joined()
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return joined.isEmpty ? nil : joined
    }
}

private struct NoteAttributedTextStyle {
    let baseFont: Font
    let boldFont: Font
    let codeFont: Font
    let textColor: Color
    let strongColor: Color
    let linkColor: Color
}

/// Converts parsed ``DashboardNoteInline`` sequences into styled SwiftUI ``AttributedString`` values.
public enum DashboardNoteAttributedTextBuilder: Sendable {
    public static func makeAttributedString(
        from inlines: [DashboardNoteInline],
        baseFont: Font,
        boldFont: Font,
        codeFont: Font,
        textColor: Color = ObserveColors.textSecondary,
        strongColor: Color = ObserveColors.textPrimary,
        linkColor: Color = ObserveColors.accentText
    ) -> AttributedString {
        let style = NoteAttributedTextStyle(
            baseFont: baseFont,
            boldFont: boldFont,
            codeFont: codeFont,
            textColor: textColor,
            strongColor: strongColor,
            linkColor: linkColor
        )
        var result = AttributedString()
        for inline in inlines {
            result.append(makeSegment(for: inline, style: style))
        }
        return result
    }

    private static func makeSegment(
        for inline: DashboardNoteInline,
        style: NoteAttributedTextStyle
    ) -> AttributedString {
        switch inline {
        case .text(let value):
            var segment = AttributedString(value)
            segment.font = style.baseFont
            segment.foregroundColor = style.textColor
            return segment
        case .strong(let value):
            var segment = AttributedString(value)
            segment.font = style.boldFont
            segment.foregroundColor = style.strongColor
            return segment
        case .emphasis(let value):
            var segment = AttributedString(value)
            segment.font = style.baseFont.italic()
            segment.foregroundColor = style.textColor
            return segment
        case .strongEmphasis(let value):
            var segment = AttributedString(value)
            segment.font = style.boldFont.italic()
            segment.foregroundColor = style.strongColor
            return segment
        case .code(let value):
            var segment = AttributedString(value)
            segment.font = style.codeFont
            segment.foregroundColor = style.strongColor
            segment.backgroundColor = ObserveColors.surfaceRecessed
            return segment
        case .link(let label, let url):
            return makeLinkSegment(label: label, url: url, style: style)
        }
    }

    private static func makeLinkSegment(
        label: String,
        url: URL,
        style: NoteAttributedTextStyle
    ) -> AttributedString {
        var segment = AttributedString(label)
        if let validated = DashboardNoteURLValidator.validate(url) {
            segment.font = style.boldFont
            segment.foregroundColor = style.linkColor
            segment.underlineStyle = .single
            segment.link = validated
        } else {
            segment.font = style.baseFont
            segment.foregroundColor = style.textColor
        }
        return segment
    }
}
