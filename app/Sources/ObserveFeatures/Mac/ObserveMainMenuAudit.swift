// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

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
        public static func buildReferenceMainMenu(for mode: ObserveWindowCommandMode) -> NSMenu {
            let mainMenu = NSMenu(title: "MainMenu")
            addAppAndFileMenus(to: mainMenu, mode: mode)
            addEditMenu(to: mainMenu, mode: mode)
            addViewMenu(to: mainMenu, mode: mode)
            addDashboardMenu(to: mainMenu, mode: mode)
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

    extension ObserveMainMenuAudit {
        private struct ReferenceMenuItem {
            let title: String
            let key: String
            let modifiers: NSEvent.ModifierFlags
            let isEnabled: Bool

            init(
                _ title: String,
                key: String = "",
                modifiers: NSEvent.ModifierFlags = [],
                enabled: Bool = true
            ) {
                self.title = title
                self.key = key
                self.modifiers = modifiers
                self.isEnabled = enabled
            }
        }

        private static func addAppAndFileMenus(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            addSubmenu(
                to: mainMenu,
                title: "Observe",
                items: [
                    ReferenceMenuItem("About Observe"),
                    ReferenceMenuItem("Settings…", key: ",", modifiers: [.command]),
                    ReferenceMenuItem("Hide Observe", key: "h", modifiers: [.command]),
                    ReferenceMenuItem("Hide Others", key: "h", modifiers: [.command, .option]),
                    ReferenceMenuItem("Quit Observe", key: "q", modifiers: [.command]),
                ]
            )
            addSubmenu(
                to: mainMenu,
                title: "File",
                items: [
                    ReferenceMenuItem("New Window", key: "n", modifiers: [.command]),
                    ReferenceMenuItem(
                        "Open Dashboard in New Window",
                        key: "n",
                        modifiers: [.command, .shift],
                        enabled: mode == .viewer
                    ),
                    ReferenceMenuItem(
                        "New Local Dashboard…",
                        key: "n",
                        modifiers: [.command, .option],
                        enabled: mode != .enrollment
                    ),
                    ReferenceMenuItem("Close Window", key: "w", modifiers: [.command]),
                    ReferenceMenuItem("Close All", key: "w", modifiers: [.command, .option]),
                ]
            )
        }

        private static func addEditMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            addSubmenu(
                to: mainMenu,
                title: "Edit",
                items: [
                    ReferenceMenuItem("Undo", key: "z", modifiers: [.command]),
                    ReferenceMenuItem("Redo", key: "z", modifiers: [.command, .shift]),
                    ReferenceMenuItem("Cut", key: "x", modifiers: [.command]),
                    ReferenceMenuItem("Copy", key: "c", modifiers: [.command]),
                    ReferenceMenuItem("Paste", key: "v", modifiers: [.command]),
                    ReferenceMenuItem("Select All", key: "a", modifiers: [.command]),
                    ReferenceMenuItem("Find…", key: "f", modifiers: [.command], enabled: mode == .viewer),
                    ReferenceMenuItem(
                        "Filter Dashboards",
                        key: "f",
                        modifiers: [.command, .option],
                        enabled: mode == .viewer
                    ),
                ]
            )
        }

        private static func addViewMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            let isViewer = mode == .viewer
            let viewMenu = addSubmenu(
                to: mainMenu,
                title: "View",
                items: [
                    ReferenceMenuItem("Show/Hide Sidebar", key: "s", modifiers: [.command, .control]),
                    ReferenceMenuItem("Show/Hide Toolbar", key: "t", modifiers: [.command, .option]),
                    ReferenceMenuItem("Dashboards", key: "1", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Issues", key: "2", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Logs", key: "3", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Metrics", key: "4", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Traces", key: "5", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Back", key: "[", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Refresh", key: "r", modifiers: [.command], enabled: mode != .enrollment),
                    ReferenceMenuItem(
                        "Pause Live Updates",
                        key: "r",
                        modifiers: [.command, .option],
                        enabled: isViewer
                    ),
                    ReferenceMenuItem(
                        "Enter Glance",
                        key: "g",
                        modifiers: [.command, .control],
                        enabled: isViewer
                    ),
                    ReferenceMenuItem("Enter Full Screen", key: "f", modifiers: [.command, .control]),
                ]
            )
            addSubmenu(
                to: viewMenu,
                title: "Time Range",
                items: [
                    ReferenceMenuItem("Last 15 minutes", key: "1", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last hour", key: "2", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last 6 hours", key: "3", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last 24 hours", key: "4", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last 7 days", key: "5", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Board Default", key: "0", modifiers: [.command, .control], enabled: isViewer),
                ]
            )
        }

        private static func addDashboardMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            let isEdit = mode == .edit
            let isViewer = mode == .viewer
            var items: [ReferenceMenuItem] = [
                isEdit
                    ? ReferenceMenuItem("Done Editing", key: "\r", modifiers: [.command])
                    : ReferenceMenuItem("Edit Dashboard", key: "e", modifiers: [.command], enabled: isViewer),
                ReferenceMenuItem("Save on This Mac", key: "s", modifiers: [.command], enabled: isEdit),
                ReferenceMenuItem("Publish…", key: "p", modifiers: [.command, .shift], enabled: isEdit),
                ReferenceMenuItem("Discard Changes…", key: "\u{8}", modifiers: [.command, .option], enabled: isEdit),
            ]
            if isEdit {
                let downArrow = String(UnicodeScalar(NSDownArrowFunctionKey)!)
                let upArrow = String(UnicodeScalar(NSUpArrowFunctionKey)!)
                items.append(contentsOf: [
                    ReferenceMenuItem("Board", key: "1", modifiers: [.command]),
                    ReferenceMenuItem("YAML", key: "2", modifiers: [.command]),
                    ReferenceMenuItem("Select Next Item", key: downArrow, modifiers: [.command, .option]),
                    ReferenceMenuItem("Select Previous Item", key: upArrow, modifiers: [.command, .option]),
                    ReferenceMenuItem("Duplicate Widget", key: "d", modifiers: [.command]),
                    ReferenceMenuItem("Delete Widget", key: "\u{8}", modifiers: [.command]),
                    ReferenceMenuItem("Move Widget Left", key: "[", modifiers: [.command]),
                    ReferenceMenuItem("Move Widget Right", key: "]", modifiers: [.command]),
                    ReferenceMenuItem("Paste YAML…"),
                ])
            }
            items.append(contentsOf: [
                ReferenceMenuItem("Duplicate to Local Board…", enabled: isViewer),
                ReferenceMenuItem("Reset On call to Default…", enabled: isViewer),
                ReferenceMenuItem("Delete Board…", enabled: isViewer),
            ])
            let dashboardMenu = addSubmenu(to: mainMenu, title: "Dashboard", items: items)
            if isEdit {
                addSubmenu(
                    to: dashboardMenu,
                    title: "Row Height",
                    items: [
                        ReferenceMenuItem("Compact", key: "1", modifiers: [.command, .option]),
                        ReferenceMenuItem("Medium", key: "2", modifiers: [.command, .option]),
                        ReferenceMenuItem("Tall", key: "3", modifiers: [.command, .option]),
                    ]
                )
            }
        }

        private static func addIssueServerWindowHelpMenus(
            to mainMenu: NSMenu,
            mode: ObserveWindowCommandMode
        ) {
            let isViewer = mode == .viewer
            addSubmenu(
                to: mainMenu,
                title: "Issue",
                items: [
                    ReferenceMenuItem("Resolve", key: "r", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Ignore", key: "i", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("File GitHub Issue…", enabled: isViewer),
                    ReferenceMenuItem("Copy Issue Link", key: "c", modifiers: [.command, .shift], enabled: isViewer),
                ]
            )
            addSubmenu(
                to: mainMenu,
                title: "Server",
                items: [
                    ReferenceMenuItem("Add Server…"),
                    ReferenceMenuItem("Manage Servers…"),
                    ReferenceMenuItem("Notification Settings…"),
                    ReferenceMenuItem("GitHub Integration…"),
                    ReferenceMenuItem("Re-enroll This Mac…", enabled: false),
                ]
            )
            addSubmenu(
                to: mainMenu,
                title: "Window",
                items: [
                    ReferenceMenuItem("Minimize", key: "m", modifiers: [.command]),
                    ReferenceMenuItem("Zoom"),
                ]
            )
            addSubmenu(
                to: mainMenu,
                title: "Help",
                items: [
                    ReferenceMenuItem("Observe Help"),
                    ReferenceMenuItem("Keyboard Shortcuts", key: "/", modifiers: [.command]),
                ]
            )
        }

        @discardableResult
        private static func addSubmenu(
            to parent: NSMenu,
            title: String,
            items: [ReferenceMenuItem]
        ) -> NSMenu {
            let holder = NSMenuItem(title: title, action: nil, keyEquivalent: "")
            let submenu = NSMenu(title: title)
            submenu.autoenablesItems = false
            for entry in items {
                let item = NSMenuItem(title: entry.title, action: nil, keyEquivalent: entry.key)
                item.keyEquivalentModifierMask = entry.modifiers
                item.isEnabled = entry.isEnabled
                submenu.addItem(item)
            }
            holder.submenu = submenu
            parent.addItem(holder)
            return submenu
        }
    }
#endif
