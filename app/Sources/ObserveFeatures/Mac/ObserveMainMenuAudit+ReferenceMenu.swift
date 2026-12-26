// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

#if os(macOS)
    import AppKit

    extension ObserveMainMenuAudit {
        internal struct ReferenceMenuItem {
            let title: String
            let key: String
            let modifiers: NSEvent.ModifierFlags
            let isEnabled: Bool
            let isChecked: Bool
            let isSeparator: Bool

            init(
                _ title: String,
                key: String = "",
                modifiers: NSEvent.ModifierFlags = [],
                enabled: Bool = true,
                checked: Bool = false
            ) {
                self.title = title
                self.key = key
                self.modifiers = modifiers
                self.isEnabled = enabled
                self.isChecked = checked
                self.isSeparator = false
            }

            static var separator: ReferenceMenuItem {
                ReferenceMenuItem(isSeparator: true)
            }

            private init(isSeparator: Bool) {
                self.title = ""
                self.key = ""
                self.modifiers = []
                self.isEnabled = false
                self.isChecked = false
                self.isSeparator = isSeparator
            }
        }

        internal static func addAppAndFileMenus(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            addSubmenu(
                to: mainMenu,
                title: "Observe",
                items: [
                    ReferenceMenuItem("About Observe"),
                    ReferenceMenuItem("Check for Updates…"),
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

        internal static func addEditMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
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

        internal static func addViewMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            let isViewer = mode == .viewer
            let viewMenu = addSubmenu(
                to: mainMenu,
                title: "View",
                items: [
                    ReferenceMenuItem("Show/Hide Sidebar", key: "s", modifiers: [.command, .control]),
                    ReferenceMenuItem("Show/Hide Toolbar", key: "t", modifiers: [.command, .option]),
                    .separator,
                    ReferenceMenuItem("Dashboards", key: "1", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Issues", key: "2", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Logs", key: "3", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Metrics", key: "4", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Traces", key: "5", modifiers: [.command], enabled: isViewer),
                    ReferenceMenuItem("Back", key: "[", modifiers: [.command], enabled: isViewer),
                    .separator,
                    ReferenceMenuItem("Refresh", key: "r", modifiers: [.command], enabled: mode != .enrollment),
                    ReferenceMenuItem(
                        "Pause Live Updates", key: "r", modifiers: [.command, .option], enabled: isViewer),
                ]
            )
            addTimeRangeSubmenu(to: viewMenu, isViewer: isViewer)
            appendItems(
                [
                    .separator,
                    ReferenceMenuItem("Enter Glance", key: "g", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Enter Full Screen", key: "f", modifiers: [.command, .control]),
                ],
                to: viewMenu
            )
        }

        private static func addTimeRangeSubmenu(to viewMenu: NSMenu, isViewer: Bool) {
            addSubmenu(
                to: viewMenu,
                title: "Time Range",
                items: [
                    ReferenceMenuItem("Last 15 minutes", key: "1", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem(
                        "Last hour",
                        key: "2",
                        modifiers: [.command, .control],
                        enabled: isViewer,
                        checked: true
                    ),
                    ReferenceMenuItem("Last 6 hours", key: "3", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last 24 hours", key: "4", modifiers: [.command, .control], enabled: isViewer),
                    ReferenceMenuItem("Last 7 days", key: "5", modifiers: [.command, .control], enabled: isViewer),
                    .separator,
                    ReferenceMenuItem("Board Default", key: "0", modifiers: [.command, .control], enabled: isViewer),
                ]
            )
        }

        internal static func addDashboardMenu(
            to mainMenu: NSMenu,
            mode: ObserveWindowCommandMode,
            selectedBoardSource: DashboardSource
        ) {
            let isEdit = mode == .edit
            let isViewer = mode == .viewer
            let canReset = isViewer && selectedBoardSource == .builtIn
            let canDelete = isViewer && (selectedBoardSource == .local || selectedBoardSource == .published)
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
                    .separator,
                    ReferenceMenuItem("Board", key: "1", modifiers: [.command], checked: true),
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
                .separator,
                ReferenceMenuItem("Duplicate to Local Board…", enabled: isViewer),
                ReferenceMenuItem("Reset On call to Default…", enabled: canReset),
                ReferenceMenuItem("Delete Board…", enabled: canDelete),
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

        internal static func addIssueServerWindowHelpMenus(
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
            addServerMenu(to: mainMenu, mode: mode)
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

        private static func addServerMenu(to mainMenu: NSMenu, mode: ObserveWindowCommandMode) {
            let isViewer = mode == .viewer
            let serverMenu = addSubmenu(
                to: mainMenu,
                title: "Server",
                items: [
                    ReferenceMenuItem("prod", enabled: mode != .edit, checked: true),
                    ReferenceMenuItem("staging", enabled: mode != .edit),
                    .separator,
                ]
            )
            addSubmenu(
                to: serverMenu,
                title: "Project",
                items: [
                    ReferenceMenuItem("All Projects", enabled: isViewer, checked: true),
                    .separator,
                    ReferenceMenuItem("game-server", enabled: isViewer),
                    ReferenceMenuItem("game-client", enabled: isViewer),
                ]
            )
            appendItems(
                [
                    .separator,
                    ReferenceMenuItem("Add Server…"),
                    ReferenceMenuItem("Manage Servers…"),
                    ReferenceMenuItem("Notification Settings…"),
                    ReferenceMenuItem("GitHub Integration…"),
                    .separator,
                    ReferenceMenuItem("Re-enroll This Mac…", enabled: false),
                ],
                to: serverMenu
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
            appendItems(items, to: submenu)
            holder.submenu = submenu
            parent.addItem(holder)
            return submenu
        }

        private static func appendItems(_ items: [ReferenceMenuItem], to menu: NSMenu) {
            for entry in items {
                if entry.isSeparator {
                    menu.addItem(.separator())
                } else {
                    let item = NSMenuItem(title: entry.title, action: nil, keyEquivalent: entry.key)
                    item.keyEquivalentModifierMask = entry.modifiers
                    item.isEnabled = entry.isEnabled
                    item.state = entry.isChecked ? .on : .off
                    menu.addItem(item)
                }
            }
        }
    }
#endif
