// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI
import Textual

/// Isolated SwiftUI adapter rendering pre-sanitized dashboard note Markdown through Textual's
/// `StructuredText` with fail-closed zero-network attachment loaders, horizontal overflow
/// containment, text selection, and Observe typography/color styling.
@MainActor
internal struct DashboardNoteStructuredTextView: View {
    let sanitizedMarkdown: String
    let presentationMode: DashboardPresentationMode

    var body: some View {
        StructuredText(sanitizedMarkdown, parser: DashboardNoteTextualParser())
            .font(baseFont)
            .foregroundStyle(ObserveColors.textSecondary)
            .textual.structuredTextStyle(
                ObserveNoteStructuredTextStyle(presentationMode: presentationMode)
            )
            .textual.highlighterTheme(.observe)
            .textual.overflowMode(.scroll)
            .textual.textSelection(.enabled)
            .textual.imageAttachmentLoader(DashboardNoteBlockedAttachmentLoader())
            .textual.emojiAttachmentLoader(DashboardNoteBlockedAttachmentLoader())
            .frame(maxWidth: .infinity, alignment: .topLeading)
    }

    private var baseFont: Font {
        presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.body
    }
}
