// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI
import Textual

internal struct DashboardNoteBlockedAttachmentError: Error, Sendable, Equatable {}

internal struct DashboardNoteNeverAttachment: Attachment {
    var description: String { "" }

    var body: some View {
        EmptyView()
    }

    func sizeThatFits(_ proposal: ProposedViewSize, in environment: TextEnvironmentValues) -> CGSize {
        .zero
    }
}

/// Fail-closed Textual attachment loader that rejects every image or custom-emoji URL immediately
/// without performing any network or disk I/O.
internal struct DashboardNoteBlockedAttachmentLoader: AttachmentLoader {
    func loadBlockedAttachment(for url: URL, text: String) async throws -> DashboardNoteNeverAttachment {
        throw DashboardNoteBlockedAttachmentError()
    }

    func attachment(
        for url: URL,
        text: String,
        environment: ColorEnvironmentValues
    ) async throws -> DashboardNoteNeverAttachment {
        try await loadBlockedAttachment(for: url, text: text)
    }
}

/// Non-interactive inline checkbox indicator for read-only GFM task list items.
internal struct DashboardNoteCheckboxAttachment: Attachment {
    let isChecked: Bool

    var selectionStyle: AttachmentSelectionStyle {
        .text
    }

    var description: String {
        isChecked ? "[x] " : "[ ] "
    }

    var body: some View {
        HStack(spacing: 0) {
            Image(systemName: isChecked ? "checkmark.square.fill" : "square")
                .resizable()
                .scaledToFit()
                .foregroundStyle(isChecked ? ObserveColors.accent : ObserveColors.textTertiary)
            Spacer(minLength: 0)
        }
        .accessibilityLabel(isChecked ? "Checked" : "Unchecked")
        .accessibilityAddTraits(.isImage)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, in environment: TextEnvironmentValues) -> CGSize {
        FontScaled.fontScaled(width: 1.2, height: 0.95).resolve(in: environment)
    }

    func baselineOffset(in environment: TextEnvironmentValues) -> CGFloat {
        FontScaled.fontScaled(-0.14).resolve(in: environment)
    }
}

/// Custom Textual `MarkupParser` providing Layer 2 security scrubbing (zero images, zero emoji
/// URLs, strictly `https://` validated links, no math code blocks) and read-only task list
/// checkbox attachment replacement.
internal struct DashboardNoteTextualParser: MarkupParser, Sendable {
    private struct TaskReplacement {
        let range: Range<AttributedString.Index>
        let isChecked: Bool
        let presentationIntent: PresentationIntent
    }

    func attributedString(for input: String) throws -> AttributedString {
        Self.parse(input)
    }

    nonisolated static func parse(_ input: String) -> AttributedString {
        guard !input.isEmpty else {
            return AttributedString()
        }
        guard
            var attributed = try? AttributedString(
                markdown: input,
                including: \.textual,
                options: .init(interpretedSyntax: .full),
                baseURL: nil
            )
        else {
            return AttributedString(input)
        }

        scrubUnsafeAttributes(in: &attributed)
        replaceTaskListCheckboxes(in: &attributed)
        return attributed
    }

    nonisolated private static func scrubUnsafeAttributes(in attributed: inout AttributedString) {
        let runs = Array(attributed.runs)
        for run in runs {
            let range = run.range
            if run.imageURL != nil {
                attributed[range].imageURL = nil
            }
            if run.textual.emojiURL != nil {
                attributed[range].textual.emojiURL = nil
            }
            if let link = run.link {
                attributed[range].link = DashboardNoteURLValidator.validate(link)
            }
            if let intent = run.presentationIntent {
                if let scrubbedIntent = scrubMathCodeBlockIntent(intent) {
                    attributed[range].presentationIntent = scrubbedIntent
                }
            }
        }
    }

    nonisolated private static func scrubMathCodeBlockIntent(_ intent: PresentationIntent) -> PresentationIntent? {
        let components = intent.components
        let containsMathCodeBlock = components.contains { component in
            if case .codeBlock(let languageHint) = component.kind {
                return languageHint?.lowercased() == "math"
            }
            return false
        }
        guard containsMathCodeBlock else {
            return nil
        }

        var rebuilt: PresentationIntent?
        for component in components.reversed() {
            let kind: PresentationIntent.Kind
            if case .codeBlock(let languageHint) = component.kind {
                if languageHint?.lowercased() == "math" {
                    kind = .codeBlock(languageHint: nil)
                } else {
                    kind = component.kind
                }
            } else {
                kind = component.kind
            }
            if let parent = rebuilt {
                rebuilt = PresentationIntent(kind, identity: component.identity, parent: parent)
            } else {
                rebuilt = PresentationIntent(kind, identity: component.identity)
            }
        }
        return rebuilt
    }

    nonisolated private static func replaceTaskListCheckboxes(in attributed: inout AttributedString) {
        var visitedListItemIDs: Set<Int> = []
        var replacements: [TaskReplacement] = []

        for run in attributed.runs {
            guard let intent = run.presentationIntent,
                let listItemID = unorderedListFirstParagraphItemID(for: intent),
                !visitedListItemIDs.contains(listItemID)
            else {
                continue
            }
            visitedListItemIDs.insert(listItemID)

            let runText = String(attributed[run.range].characters)
            guard let match = matchTaskPrefix(in: runText) else {
                continue
            }
            let prefixEnd = attributed.index(run.range.lowerBound, offsetByCharacters: match.length)
            replacements.append(
                TaskReplacement(
                    range: run.range.lowerBound..<prefixEnd,
                    isChecked: match.isChecked,
                    presentationIntent: intent
                )
            )
        }

        for replacement in replacements.reversed() {
            var placeholder = AttributedString("\u{FFFC}")
            placeholder.presentationIntent = replacement.presentationIntent
            placeholder.textual.attachment = AnyAttachment(
                DashboardNoteCheckboxAttachment(isChecked: replacement.isChecked)
            )
            attributed.replaceSubrange(replacement.range, with: placeholder)
        }
    }

    nonisolated private static func unorderedListFirstParagraphItemID(for intent: PresentationIntent) -> Int? {
        let components = intent.components
        guard components.count >= 3 else {
            return nil
        }
        guard case .paragraph = components[0].kind,
            case .listItem = components[1].kind,
            case .unorderedList = components[2].kind
        else {
            return nil
        }
        return components[1].identity
    }

    nonisolated private static func matchTaskPrefix(in text: String) -> (isChecked: Bool, length: Int)? {
        if text.hasPrefix("[ ] ") {
            return (false, 4)
        }
        if text.hasPrefix("[x] ") || text.hasPrefix("[X] ") {
            return (true, 4)
        }
        if text == "[ ]" {
            return (false, 3)
        }
        if text == "[x]" || text == "[X]" {
            return (true, 3)
        }
        return nil
    }
}

internal struct DashboardNoteTextualInspection: Sendable {
    let links: [URL]
    let imageURLCount: Int
    let emojiURLCount: Int
    let checkboxDescriptions: [String]
    let hasHeaderIntent: Bool
    let hasBlockQuoteIntent: Bool
    let hasTableIntent: Bool
    let hasUnorderedListIntent: Bool
    let hasOrderedListIntent: Bool
    let hasThematicBreakIntent: Bool
    let hasMathCodeBlockIntent: Bool
    let plainText: String
}

private struct NoteIntentFlags {
    var hasHeader = false
    var hasBlockQuote = false
    var hasTable = false
    var hasUnorderedList = false
    var hasOrderedList = false
    var hasThematicBreak = false
    var hasMathCodeBlock = false

    mutating func record(_ intent: PresentationIntent?) {
        for component in intent?.components ?? [] {
            record(component.kind)
        }
    }

    private mutating func record(_ kind: PresentationIntent.Kind) {
        switch kind {
        case .header:
            hasHeader = true
        case .blockQuote:
            hasBlockQuote = true
        case .table:
            hasTable = true
        case .unorderedList:
            hasUnorderedList = true
        case .orderedList:
            hasOrderedList = true
        case .thematicBreak:
            hasThematicBreak = true
        case .codeBlock(let languageHint) where languageHint?.lowercased() == "math":
            hasMathCodeBlock = true
        default:
            break
        }
    }
}

extension DashboardNoteTextualParser {
    nonisolated internal static func inspect(_ input: String) -> DashboardNoteTextualInspection {
        let attributed = parse(input)
        var links: [URL] = []
        var imageURLCount = 0
        var emojiURLCount = 0
        var checkboxDescriptions: [String] = []
        var flags = NoteIntentFlags()

        for run in attributed.runs {
            if let link = run.link { links.append(link) }
            if run.imageURL != nil { imageURLCount += 1 }
            if run.textual.emojiURL != nil { emojiURLCount += 1 }
            if let attachment = run.textual.attachment {
                checkboxDescriptions.append(attachment.description)
            }
            flags.record(run.presentationIntent)
        }

        return DashboardNoteTextualInspection(
            links: links,
            imageURLCount: imageURLCount,
            emojiURLCount: emojiURLCount,
            checkboxDescriptions: checkboxDescriptions,
            hasHeaderIntent: flags.hasHeader,
            hasBlockQuoteIntent: flags.hasBlockQuote,
            hasTableIntent: flags.hasTable,
            hasUnorderedListIntent: flags.hasUnorderedList,
            hasOrderedListIntent: flags.hasOrderedList,
            hasThematicBreakIntent: flags.hasThematicBreak,
            hasMathCodeBlockIntent: flags.hasMathCodeBlock,
            plainText: String(attributed.characters)
        )
    }

    nonisolated internal static func blockedLoaderRejects(_ url: URL) async -> Bool {
        let loader = DashboardNoteBlockedAttachmentLoader()
        do {
            _ = try await loader.loadBlockedAttachment(for: url, text: "blocked")
            return false
        } catch is DashboardNoteBlockedAttachmentError {
            return true
        } catch {
            return true
        }
    }
}
