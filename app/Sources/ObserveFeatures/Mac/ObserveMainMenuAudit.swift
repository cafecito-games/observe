// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

#if os(macOS)
    import AppKit

    /// Normalized `(keyEquivalent, modifierMask)` key for automated `NSApp.mainMenu` collision audits.
    public struct ObserveMenuKeyCombination: Hashable, Sendable, CustomStringConvertible {
        public let keyEquivalent: String
        public let modifierRawValue: UInt

        public init(keyEquivalent: String, modifierMask: NSEvent.ModifierFlags) {
            let relevant: NSEvent.ModifierFlags = [.command, .option, .control, .shift]
            self.keyEquivalent = keyEquivalent.lowercased()
            self.modifierRawValue = modifierMask.intersection(relevant).rawValue
        }

        public var description: String {
            let flags = NSEvent.ModifierFlags(rawValue: modifierRawValue)
            var prefix = ""
            if flags.contains(.control) { prefix += "⌃" }
            if flags.contains(.option) { prefix += "⌥" }
            if flags.contains(.shift) { prefix += "⇧" }
            if flags.contains(.command) { prefix += "⌘" }
            return "\(prefix)\(keyEquivalent)"
        }
    }

    /// Single enabled menu item discovered during recursive `NSMenu` auditing.
    public struct ObserveMenuItemRecord: Sendable, Equatable {
        public let menuPath: String
        public let title: String
        public let combination: ObserveMenuKeyCombination

        public init(menuPath: String, title: String, combination: ObserveMenuKeyCombination) {
            self.menuPath = menuPath
            self.title = title
            self.combination = combination
        }
    }

    /// Recursive `NSMenu` shortcut-collision auditor and AppKit menu sanitizer (§4.3.2 P0 gate).
    @MainActor
    public enum ObserveMainMenuAudit {
        /// Removes AppKit's stock `"Use Selection for Find"` (`⌘E`) item if AppKit injected a
        /// Find submenu into Edit, keeping `⌘E` exclusively bound to `Dashboard ▸ Edit Dashboard`.
        public static func stripConflictingSystemFindItems(in mainMenu: NSMenu?) {
            guard let mainMenu else { return }
            stripUseSelectionForFind(in: mainMenu)
        }

        private static func stripUseSelectionForFind(in menu: NSMenu) {
            for item in menu.items {
                let flags = item.keyEquivalentModifierMask.intersection([.command, .option, .control, .shift])
                let isSelectionForFind =
                    item.keyEquivalent.lowercased() == "e"
                    && flags == .command
                    && item.title.localizedCaseInsensitiveContains("Selection for Find")
                if isSelectionForFind {
                    item.keyEquivalent = ""
                    item.isEnabled = false
                    item.isHidden = true
                }
                if let submenu = item.submenu {
                    stripUseSelectionForFind(in: submenu)
                }
            }
        }

        /// Recursively enumerates every visible, enabled item in `rootMenu` that carries a
        /// non-empty `keyEquivalent`.
        public static func enabledShortcutItems(in rootMenu: NSMenu) -> [ObserveMenuItemRecord] {
            var results: [ObserveMenuItemRecord] = []
            collect(menu: rootMenu, pathPrefix: "", into: &results)
            return results
        }

        /// Returns all duplicate `(keyEquivalent, modifierMask)` groups among enabled items.
        public static func duplicateEnabledShortcuts(
            in rootMenu: NSMenu
        ) -> [ObserveMenuKeyCombination: [ObserveMenuItemRecord]] {
            let items = enabledShortcutItems(in: rootMenu)
            let grouped = Dictionary(grouping: items, by: \.combination)
            return grouped.filter { $0.value.count > 1 }
        }

        /// Builds a live `NSMenu` representation of `ObserveCommands` for `mode` so automated tests
        /// can verify zero enabled collisions in `.viewer`, `.edit`, and `.enrollment` states.
        public static func buildReferenceMainMenu(
            for mode: ObserveWindowCommandMode,
            selectedBoardSource: DashboardSource = .builtIn
        ) -> NSMenu {
            let mainMenu = NSMenu(title: "MainMenu")
            addAppAndFileMenus(to: mainMenu, mode: mode)
            addEditMenu(to: mainMenu, mode: mode)
            addViewMenu(to: mainMenu, mode: mode)
            addDashboardMenu(to: mainMenu, mode: mode, selectedBoardSource: selectedBoardSource)
            addIssueServerWindowHelpMenus(to: mainMenu, mode: mode)
            stripConflictingSystemFindItems(in: mainMenu)
            return mainMenu
        }

        private static func collect(
            menu: NSMenu,
            pathPrefix: String,
            into results: inout [ObserveMenuItemRecord]
        ) {
            for item in menu.items {
                guard !item.isHidden, !item.isSeparatorItem else { continue }
                let nextPath = pathPrefix.isEmpty ? item.title : "\(pathPrefix) ▸ \(item.title)"
                if let submenu = item.submenu {
                    if item.isEnabled {
                        collect(menu: submenu, pathPrefix: nextPath, into: &results)
                    }
                    continue
                }
                guard item.isEnabled, !item.keyEquivalent.isEmpty else { continue }
                let combo = ObserveMenuKeyCombination(
                    keyEquivalent: item.keyEquivalent,
                    modifierMask: item.keyEquivalentModifierMask
                )
                results.append(
                    ObserveMenuItemRecord(menuPath: nextPath, title: item.title, combination: combo)
                )
            }
        }
    }
#endif
