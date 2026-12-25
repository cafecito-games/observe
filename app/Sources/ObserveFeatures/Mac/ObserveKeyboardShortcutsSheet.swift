// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI

/// Single row in the macOS Help ▸ Keyboard Shortcuts (`⌘/`) reference sheet (§4.3.1, S511-17).
public struct ObserveKeyboardShortcutEntry: Identifiable, Sendable, Hashable {
    public let id: String
    public let title: String
    public let shortcut: String
    public let note: String?

    public init(title: String, shortcut: String, note: String? = nil) {
        self.id = "\(title)::\(shortcut)"
        self.title = title
        self.shortcut = shortcut
        self.note = note
    }
}

/// Grouped section of keyboard shortcuts presented in ``ObserveKeyboardShortcutsSheet``.
public struct ObserveKeyboardShortcutSection: Identifiable, Sendable, Hashable {
    public var id: String { title }
    public let title: String
    public let entries: [ObserveKeyboardShortcutEntry]

    public init(title: String, entries: [ObserveKeyboardShortcutEntry]) {
        self.title = title
        self.entries = entries
    }
}

/// Complete catalog of every keyboard shortcut exposed by `ObserveCommands` (§4.3.1).
public enum ObserveKeyboardShortcutCatalog: Sendable {
    public static let sections: [ObserveKeyboardShortcutSection] = [
        ObserveKeyboardShortcutSection(
            title: "Windows & Files",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Settings…", shortcut: "⌘,"),
                ObserveKeyboardShortcutEntry(title: "New Window", shortcut: "⌘N"),
                ObserveKeyboardShortcutEntry(title: "Open Dashboard in New Window", shortcut: "⇧⌘N"),
                ObserveKeyboardShortcutEntry(title: "New Local Dashboard…", shortcut: "⌥⌘N"),
                ObserveKeyboardShortcutEntry(title: "Close Window", shortcut: "⌘W"),
                ObserveKeyboardShortcutEntry(title: "Close All Windows", shortcut: "⌥⌘W"),
            ]
        ),
        ObserveKeyboardShortcutSection(
            title: "Navigation & View",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Show / Hide Sidebar", shortcut: "⌃⌘S"),
                ObserveKeyboardShortcutEntry(title: "Show / Hide Toolbar", shortcut: "⌥⌘T"),
                ObserveKeyboardShortcutEntry(title: "Dashboards", shortcut: "⌘1", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Issues", shortcut: "⌘2", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Logs", shortcut: "⌘3", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Metrics", shortcut: "⌘4", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Traces", shortcut: "⌘5", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Back", shortcut: "⌘[", note: "Viewer"),
                ObserveKeyboardShortcutEntry(title: "Find…", shortcut: "⌘F"),
                ObserveKeyboardShortcutEntry(title: "Filter Dashboards", shortcut: "⌥⌘F"),
                ObserveKeyboardShortcutEntry(title: "Enter Glance", shortcut: "⌃⌘G"),
                ObserveKeyboardShortcutEntry(title: "Enter Full Screen", shortcut: "⌃⌘F"),
            ]
        ),
        ObserveKeyboardShortcutSection(
            title: "Live Data & Time Range",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Refresh", shortcut: "⌘R"),
                ObserveKeyboardShortcutEntry(title: "Pause / Resume Live Updates", shortcut: "⌥⌘R"),
                ObserveKeyboardShortcutEntry(title: "Last 15 minutes", shortcut: "⌃⌘1"),
                ObserveKeyboardShortcutEntry(title: "Last hour", shortcut: "⌃⌘2"),
                ObserveKeyboardShortcutEntry(title: "Last 6 hours", shortcut: "⌃⌘3"),
                ObserveKeyboardShortcutEntry(title: "Last 24 hours", shortcut: "⌃⌘4"),
                ObserveKeyboardShortcutEntry(title: "Last 7 days", shortcut: "⌃⌘5"),
                ObserveKeyboardShortcutEntry(title: "Board Default Range", shortcut: "⌃⌘0"),
            ]
        ),
        ObserveKeyboardShortcutSection(
            title: "Dashboard Editing",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Edit Dashboard", shortcut: "⌘E"),
                ObserveKeyboardShortcutEntry(title: "Done Editing", shortcut: "⌘⏎"),
                ObserveKeyboardShortcutEntry(title: "Save on This Mac", shortcut: "⌘S"),
                ObserveKeyboardShortcutEntry(title: "Publish…", shortcut: "⇧⌘P"),
                ObserveKeyboardShortcutEntry(title: "Discard Changes…", shortcut: "⌥⌘⌫"),
                ObserveKeyboardShortcutEntry(title: "Board / YAML Surface", shortcut: "⌘1 / ⌘2", note: "Edit"),
                ObserveKeyboardShortcutEntry(title: "Select Next / Previous Item", shortcut: "⌥⌘↓ / ⌥⌘↑", note: "Edit"),
                ObserveKeyboardShortcutEntry(title: "Duplicate Widget", shortcut: "⌘D", note: "Edit"),
                ObserveKeyboardShortcutEntry(title: "Delete Widget", shortcut: "⌘⌫", note: "Edit"),
                ObserveKeyboardShortcutEntry(title: "Move Widget Left / Right", shortcut: "⌘[ / ⌘]", note: "Edit"),
                ObserveKeyboardShortcutEntry(
                    title: "Row Height (Compact / Medium / Tall)",
                    shortcut: "⌥⌘1 / 2 / 3",
                    note: "Edit"
                ),
            ]
        ),
        ObserveKeyboardShortcutSection(
            title: "Issues",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Resolve Issue", shortcut: "⌃⌘R"),
                ObserveKeyboardShortcutEntry(title: "Ignore Issue", shortcut: "⌃⌘I"),
                ObserveKeyboardShortcutEntry(title: "File GitHub Issue…", shortcut: "Menu"),
                ObserveKeyboardShortcutEntry(title: "Copy Issue Link", shortcut: "⇧⌘C"),
            ]
        ),
        ObserveKeyboardShortcutSection(
            title: "Help",
            entries: [
                ObserveKeyboardShortcutEntry(title: "Keyboard Shortcuts", shortcut: "⌘/")
            ]
        ),
    ]
}

/// Modal reference sheet presented by Help ▸ Keyboard Shortcuts (`⌘/`).
@MainActor
public struct ObserveKeyboardShortcutsSheet: View {
    public let onDismiss: () -> Void

    public init(onDismiss: @escaping () -> Void) {
        self.onDismiss = onDismiss
    }

    public var body: some View {
        let sections = ObserveKeyboardShortcutCatalog.sections
        let leadingTitles: Set<String> = ["Windows & Files", "Live Data & Time Range", "Issues", "Help"]
        let leadingSections = sections.filter { leadingTitles.contains($0.title) }
        let trailingSections = sections.filter { !leadingTitles.contains($0.title) }

        ScrollView {
            HStack(alignment: .top, spacing: 18) {
                VStack(alignment: .leading, spacing: 14) {
                    ForEach(leadingSections) { section in
                        sectionCard(section)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading)

                VStack(alignment: .leading, spacing: 14) {
                    ForEach(trailingSections) { section in
                        sectionCard(section)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
            .padding(16)
        }
        .frame(minWidth: 680, idealWidth: 760, minHeight: 540, idealHeight: 840)
        .observeSheetChrome(
            title: "Keyboard Shortcuts",
            cancellation: ObserveSheetAction("Done", action: onDismiss)
        )
    }

    private func sectionCard(_ section: ObserveKeyboardShortcutSection) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text(section.title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            VStack(spacing: 0) {
                ForEach(Array(section.entries.enumerated()), id: \.element.id) { index, entry in
                    if index > 0 {
                        Divider().overlay(ObserveColors.borderSubtle)
                    }
                    HStack(spacing: ObserveSpacing.sm) {
                        Text(entry.title)
                            .font(ObserveTypography.body)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .lineLimit(1)

                        if let note = entry.note {
                            Text(note)
                                .font(ObserveTypography.caption)
                                .foregroundStyle(ObserveColors.textTertiary)
                        }

                        Spacer(minLength: ObserveSpacing.sm)

                        Text(entry.shortcut)
                            .font(ObserveTypography.code)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(ObserveColors.surfaceRecessed)
                            .overlay(
                                RoundedRectangle(cornerRadius: 4, style: .continuous)
                                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                            )
                            .clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
                    }
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, 4)
                }
            }
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
    }
}
