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
/// Renders bounded, sanitized GitHub-Flavored Markdown (headings, block quotes, tables, nested
/// lists, read-only task lists, thematic breaks, emphasis, strikethrough, inline/fenced code, and
/// validated `https://` links) with selectable text, bounded horizontal overflow, zero network
/// requests, and defense-in-depth URL scheme validation before invoking external navigation.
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
                DashboardNoteStructuredTextView(
                    sanitizedMarkdown: document.sanitizedMarkdown,
                    presentationMode: presentationMode
                )

                if document.isTruncated {
                    Text("Note truncated for display.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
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
}
