// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Outcome of validating and dispatching a link activation inside a `note` dashboard widget.
public enum DashboardNoteLinkDisposition: Sendable, Equatable {
    case handled(URL)
    case systemBrowser(URL)
    case discarded
}

/// Concrete SwiftUI renderer for the static `note` dashboard widget.
///
/// Renders the safe Markdown subset (headings, emphasis, inline/fenced code, lists, and validated
/// `https://` links) with selectable text, bounded layout, and defense-in-depth URL scheme
/// validation before invoking external navigation or the system browser.
@MainActor
public struct DashboardNoteWidgetView: View {
    public let document: DashboardNoteDocument
    public let presentationMode: DashboardPresentationMode
    private let openExternalURL: (@MainActor (URL) -> Void)?

    public init(
        document: DashboardNoteDocument,
        presentationMode: DashboardPresentationMode = .viewer,
        openExternalURL: (@MainActor (URL) -> Void)? = nil
    ) {
        self.document = document
        self.presentationMode = presentationMode
        self.openExternalURL = openExternalURL
    }

    public var body: some View {
        if document.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "doc.text",
                title: "Empty note",
                subtitle: "This note widget has no displayable content."
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                ForEach(Array(document.blocks.enumerated()), id: \.offset) { _, block in
                    blockView(block)
                }

                if document.isTruncated {
                    Text("Note truncated for display.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .textSelection(.enabled)
            .environment(
                \.openURL,
                OpenURLAction { url in
                    Self.handleLinkActivation(url, openExternalURL: openExternalURL)
                }
            )
        }
    }

    /// Defense-in-depth resolver invoked whenever a note link is activated.
    ///
    /// Rejects any non-`https` or malformed URL with `.discarded`. Validated `https://` URLs route
    /// to `openExternalURL` when provided, or open in the system browser via `.systemBrowser`.
    @MainActor
    public static func resolveLinkActivation(
        _ url: URL,
        openExternalURL: (@MainActor (URL) -> Void)?
    ) -> DashboardNoteLinkDisposition {
        guard let validated = DashboardNoteURLValidator.validate(url) else {
            return .discarded
        }
        if let openExternalURL {
            openExternalURL(validated)
            return .handled(validated)
        }
        return .systemBrowser(validated)
    }

    @MainActor
    public static func handleLinkActivation(
        _ url: URL,
        openExternalURL: (@MainActor (URL) -> Void)?
    ) -> OpenURLAction.Result {
        switch resolveLinkActivation(url, openExternalURL: openExternalURL) {
        case .handled:
            return .handled
        case .systemBrowser(let validated):
            return .systemAction(validated)
        case .discarded:
            return .discarded
        }
    }

    @ViewBuilder
    private func blockView(_ block: DashboardNoteBlock) -> some View {
        switch block {
        case .heading(let level, let inlines):
            headingBlockView(level: level, inlines: inlines)
        case .paragraph(let inlines):
            inlineText(inlines)
        case .unorderedList(let items):
            unorderedListBlockView(items)
        case .orderedList(let items):
            orderedListBlockView(items)
        case .codeBlock(let code):
            codeBlockView(code)
        }
    }

    private func headingBlockView(level: Int, inlines: [DashboardNoteInline]) -> some View {
        let font = headingFont(for: level)
        return Text(
            DashboardNoteAttributedTextBuilder.makeAttributedString(
                from: inlines,
                baseFont: font,
                boldFont: font,
                codeFont: codeFont,
                textColor: ObserveColors.textPrimary,
                strongColor: ObserveColors.textPrimary
            )
        )
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityAddTraits(.isHeader)
    }

    private func inlineText(_ inlines: [DashboardNoteInline]) -> some View {
        Text(
            DashboardNoteAttributedTextBuilder.makeAttributedString(
                from: inlines,
                baseFont: bodyFont,
                boldFont: boldBodyFont,
                codeFont: codeFont
            )
        )
        .fixedSize(horizontal: false, vertical: true)
    }

    private func unorderedListBlockView(_ items: [[DashboardNoteInline]]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, inlines in
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text("•")
                        .font(boldBodyFont)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .accessibilityHidden(true)

                    inlineText(inlines)
                }
            }
        }
    }

    private func orderedListBlockView(_ items: [DashboardNoteOrderedListItem]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text("\(item.number).")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .monospacedDigit()

                    inlineText(item.inlines)
                }
            }
        }
    }

    private func codeBlockView(_ code: String) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            Text(code)
                .font(codeFont)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: true, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private var bodyFont: Font {
        presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.body
    }

    private var boldBodyFont: Font {
        presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.bodySemibold
    }

    private var codeFont: Font {
        presentationMode == .glance ? ObserveTypography.body.monospaced() : ObserveTypography.code
    }

    private func headingFont(for level: Int) -> Font {
        switch (level, presentationMode) {
        case (1, .glance):
            return ObserveTypography.detailTitle
        case (_, .glance):
            return ObserveTypography.statValue
        case (1, .viewer):
            return ObserveTypography.cardTitle
        case (2, .viewer):
            return ObserveTypography.bodySemibold
        default:
            return ObserveTypography.captionSemibold
        }
    }
}
