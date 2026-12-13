// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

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
        case .strikethrough(let value):
            var segment = AttributedString(value)
            segment.font = style.baseFont
            segment.foregroundColor = style.textColor
            segment.strikethroughStyle = .single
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
