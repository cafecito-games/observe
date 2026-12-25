// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

#if os(macOS)
    import AppKit

    /// Visual inspection card mirroring a live `NSMenu` or context menu's items, checkmarks,
    /// disabled styling, dividers, and key equivalents for off-screen verification captures.
    @MainActor
    internal struct ObserveRenderedMenuCardView: View {
        let title: String
        let entries: [MenuEntry]

        struct MenuEntry: Identifiable {
            let id = UUID()
            let title: String
            let shortcut: String
            let isEnabled: Bool
            let isChecked: Bool
            let isDivider: Bool
            let isSubmenu: Bool
        }

        var body: some View {
            VStack(alignment: .leading, spacing: 4) {
                Text(title)
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 10)
                    .padding(.bottom, 2)

                VStack(alignment: .leading, spacing: 2) {
                    ForEach(entries) { entry in
                        entryRow(entry)
                    }
                }
                .padding(.vertical, 6)
                .background(.regularMaterial)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .stroke(ObserveColors.borderStrong, lineWidth: 1)
                )
            }
            .frame(width: 272, alignment: .topLeading)
        }

        @ViewBuilder
        private func entryRow(_ entry: MenuEntry) -> some View {
            if entry.isDivider {
                Divider().padding(.vertical, 3)
            } else {
                HStack(spacing: 8) {
                    Image(systemName: entry.isChecked ? "checkmark" : "")
                        .font(.system(size: 10, weight: .semibold))
                        .frame(width: 12)
                    Text(entry.title)
                        .font(.system(size: 13))
                        .lineLimit(1)
                    Spacer(minLength: 14)
                    if entry.isSubmenu {
                        Image(systemName: "chevron.right")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(.secondary)
                    } else if !entry.shortcut.isEmpty {
                        Text(entry.shortcut)
                            .font(.system(size: 12).monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
                .foregroundStyle(entry.isEnabled ? .primary : .tertiary)
                .padding(.horizontal, 10)
                .padding(.vertical, 3)
            }
        }

        static func fromNSMenu(_ menu: NSMenu, title: String) -> ObserveRenderedMenuCardView {
            let entries = menu.items.map { item -> MenuEntry in
                if item.isSeparatorItem {
                    return MenuEntry(
                        title: "",
                        shortcut: "",
                        isEnabled: false,
                        isChecked: false,
                        isDivider: true,
                        isSubmenu: false
                    )
                }
                let shortcut = formatShortcut(
                    key: item.keyEquivalent,
                    modifiers: item.keyEquivalentModifierMask
                )
                return MenuEntry(
                    title: item.title,
                    shortcut: shortcut,
                    isEnabled: item.isEnabled,
                    isChecked: item.state == .on,
                    isDivider: false,
                    isSubmenu: item.submenu != nil
                )
            }
            return ObserveRenderedMenuCardView(title: title, entries: entries)
        }

        private static func formatShortcut(key: String, modifiers: NSEvent.ModifierFlags) -> String {
            guard !key.isEmpty else { return "" }
            var out = ""
            if modifiers.contains(.control) { out += "⌃" }
            if modifiers.contains(.option) { out += "⌥" }
            if modifiers.contains(.shift) { out += "⇧" }
            if modifiers.contains(.command) { out += "⌘" }
            switch key {
            case "\r": out += "⏎"
            case "\u{8}": out += "⌫"
            case String(UnicodeScalar(NSDownArrowFunctionKey)!): out += "↓"
            case String(UnicodeScalar(NSUpArrowFunctionKey)!): out += "↑"
            default: out += key.uppercased()
            }
            return out
        }
    }
#endif
