// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

#if os(macOS)
    import AppKit
#endif

/// Complete macOS menu bar command suite implementing §4.3.1 (`Observe`, `File`, `Edit`, `View`,
/// `Dashboard`, `Issue`, `Server`, `Window`, `Help`) with strict mode-exclusive dual shortcuts
/// (§4.3.2) so zero enabled items ever share a key equivalent.
public struct ObserveCommands: Commands {
    @FocusedValue(\.observeWindowCommandTarget) private var target
    @FocusedValue(\.observeRefreshAction) private var refreshAction
    @FocusedValue(\.observeLiveUpdatesPause) private var liveUpdatesPause
    @FocusedValue(\.observeIssueCommandContext) private var issueContext
    @FocusedValue(\.observeProjectCommandContext) private var projectContext

    private let coordinator: ObserveMacAppCoordinator

    public init(coordinator: ObserveMacAppCoordinator = .shared) {
        self.coordinator = coordinator
    }

    private var isViewerMode: Bool {
        target?.mode == .viewer
    }

    private var isEditMode: Bool {
        target?.mode == .edit
    }

    public var body: some Commands {
        CommandGroup(replacing: .appInfo) {
            Button("About Observe") {
                #if os(macOS)
                    coordinator.showAboutPanel()
                #endif
            }
            ObserveCheckForUpdatesMenuItem(coordinator: coordinator)
        }

        CommandGroup(after: .newItem) {
            fileMenuItems
        }

        CommandGroup(after: .textEditing) {
            editSearchMenuItems
        }

        SidebarCommands()
        ToolbarCommands()
        InspectorCommands()

        CommandGroup(after: .toolbar) {
            viewNavigationMenuItems
        }

        CommandMenu("Dashboard") {
            dashboardMenuItems
        }

        CommandMenu("Issue") {
            issueMenuItems
        }

        CommandMenu("Server") {
            serverMenuItems
        }

        CommandGroup(replacing: .help) {
            helpMenuItems
        }
    }
}

extension ObserveCommands {
    @ViewBuilder
    private var fileMenuItems: some View {
        Button("Open Dashboard in New Window") {
            target?.openCurrentDashboardInNewWindow()
        }
        .keyboardShortcut("n", modifiers: [.command, .shift])
        .disabled(!isViewerMode)

        Button("New Local Dashboard…") {
            target?.createNewLocalDashboard()
        }
        .keyboardShortcut("n", modifiers: [.command, .option])
        .disabled(target == nil || target?.mode == .enrollment)
    }

    @ViewBuilder
    private var editSearchMenuItems: some View {
        Divider()

        Button("Find…") {
            target?.focusFindField()
        }
        .keyboardShortcut("f", modifiers: [.command])
        .disabled(!isViewerMode)

        Button("Filter Dashboards") {
            target?.focusSidebarFilter()
        }
        .keyboardShortcut("f", modifiers: [.command, .option])
        .disabled(!isViewerMode)
    }

    @ViewBuilder
    private var viewNavigationMenuItems: some View {
        Divider()

        Button("Dashboards") { target?.selectTab(.dashboards) }
            .keyboardShortcut("1", modifiers: [.command])
            .disabled(!isViewerMode)

        Button("Issues") { target?.selectTab(.issues) }
            .keyboardShortcut("2", modifiers: [.command])
            .disabled(!isViewerMode)

        Button("Logs") { target?.selectTab(.logs) }
            .keyboardShortcut("3", modifiers: [.command])
            .disabled(!isViewerMode)

        Button("Metrics") { target?.selectTab(.metrics) }
            .keyboardShortcut("4", modifiers: [.command])
            .disabled(!isViewerMode)

        Button("Traces") { target?.selectTab(.traces) }
            .keyboardShortcut("5", modifiers: [.command])
            .disabled(!isViewerMode)

        Button("Back") { target?.goBack() }
            .keyboardShortcut("[", modifiers: [.command])
            .disabled(!(isViewerMode && target?.canGoBack == true))

        Divider()

        Button("Refresh") {
            guard let refreshAction else { return }
            Task { @MainActor in await refreshAction() }
        }
        .keyboardShortcut("r", modifiers: [.command])
        .disabled(refreshAction == nil)

        Button(liveUpdatesPause?.isPaused == true ? "Resume Live Updates" : "Pause Live Updates") {
            liveUpdatesPause?.toggle()
        }
        .keyboardShortcut("r", modifiers: [.command, .option])
        .disabled(liveUpdatesPause == nil)

        timeRangeSubmenu

        Divider()

        Button(target?.isInGlance == true ? "Exit Glance" : "Enter Glance") {
            target?.toggleGlance()
        }
        .keyboardShortcut("g", modifiers: [.command, .control])
        .disabled(!(isViewerMode && (target?.canEnterGlance == true || target?.isInGlance == true)))
    }

    private var timeRangeSubmenu: some View {
        Menu("Time Range") {
            timeRangeMenuItem(title: "Last 15 minutes", range: .last15Minutes, key: "1")
            timeRangeMenuItem(title: "Last hour", range: .last1Hour, key: "2")
            timeRangeMenuItem(title: "Last 6 hours", range: .last6Hours, key: "3")
            timeRangeMenuItem(title: "Last 24 hours", range: .last24Hours, key: "4")
            timeRangeMenuItem(title: "Last 7 days", range: .last7Days, key: "5")

            Divider()

            let defaultTitle =
                target?.boardDefaultRangeLabel
                .map { "Board Default (\($0))" } ?? "Board Default"
            Button {
                target?.selectTimeRange(nil)
            } label: {
                if target?.isUsingBoardDefaultRange == true {
                    Label(defaultTitle, systemImage: "checkmark")
                } else {
                    Text(defaultTitle)
                }
            }
            .keyboardShortcut("0", modifiers: [.command, .control])
            .disabled(!(isViewerMode && target?.boardDefaultRangeLabel != nil))
        }
        .disabled(!isViewerMode)
    }

    @ViewBuilder
    private func timeRangeMenuItem(
        title: String,
        range: TimeRange,
        key: KeyEquivalent
    ) -> some View {
        let isSelected = target?.isUsingBoardDefaultRange == false && target?.activeRange == range
        Button {
            target?.selectTimeRange(range)
        } label: {
            if isSelected {
                Label(title, systemImage: "checkmark")
            } else {
                Text(title)
            }
        }
        .keyboardShortcut(key, modifiers: [.command, .control])
        .disabled(!isViewerMode)
    }

    @ViewBuilder
    private var dashboardMenuItems: some View {
        if isEditMode {
            Button("Done Editing") { target?.toggleEditMode() }
                .keyboardShortcut(.return, modifiers: [.command])
        } else {
            Button("Edit Dashboard") { target?.toggleEditMode() }
                .keyboardShortcut("e", modifiers: [.command])
                .disabled(!(isViewerMode && target?.canEditDashboard == true))
        }

        Button("Save on This Mac") { target?.saveLocal() }
            .keyboardShortcut("s", modifiers: [.command])
            .disabled(!(isEditMode && target?.canSaveLocal == true))

        Button("Publish…") { target?.publish() }
            .keyboardShortcut("p", modifiers: [.command, .shift])
            .disabled(!(isEditMode && target?.canPublish == true))

        Button("Discard Changes…") { target?.discardChanges() }
            .keyboardShortcut(.delete, modifiers: [.command, .option])
            .disabled(!isEditMode)

        if isEditMode {
            dashboardEditModeItems
        }

        Divider()

        Button("Duplicate to Local Board…") { target?.duplicateBoard() }
            .disabled(!(isViewerMode && target?.canDuplicateBoard == true))

        Button("Reset On call to Default…") { target?.resetOnCall() }
            .disabled(!(isViewerMode && target?.canResetOnCall == true))

        Button("Delete Board…") { target?.deleteBoard() }
            .disabled(!(isViewerMode && target?.canDeleteBoard == true))
    }

    @ViewBuilder
    private var dashboardEditModeItems: some View {
        Divider()

        Button {
            target?.selectEditTab(.board)
        } label: {
            if target?.editTab == .board {
                Label("Board", systemImage: "checkmark")
            } else {
                Text("Board")
            }
        }
        .keyboardShortcut("1", modifiers: [.command])

        Button {
            target?.selectEditTab(.yaml)
        } label: {
            if target?.editTab == .yaml {
                Label("YAML", systemImage: "checkmark")
            } else {
                Text("YAML")
            }
        }
        .keyboardShortcut("2", modifiers: [.command])

        Button("Select Next Item") { target?.selectNextEditItem() }
            .keyboardShortcut(.downArrow, modifiers: [.command, .option])

        Button("Select Previous Item") { target?.selectPreviousEditItem() }
            .keyboardShortcut(.upArrow, modifiers: [.command, .option])

        Button("Duplicate Widget") { target?.duplicateWidget() }
            .keyboardShortcut("d", modifiers: [.command])

        Button("Delete Widget") { target?.deleteWidget() }
            .keyboardShortcut(.delete, modifiers: [.command])

        Button("Move Widget Left") { target?.moveWidgetLeft() }
            .keyboardShortcut("[", modifiers: [.command])

        Button("Move Widget Right") { target?.moveWidgetRight() }
            .keyboardShortcut("]", modifiers: [.command])

        Menu("Row Height") {
            Button("Compact") { target?.setRowHeight(.compact) }
                .keyboardShortcut("1", modifiers: [.command, .option])
            Button("Medium") { target?.setRowHeight(.medium) }
                .keyboardShortcut("2", modifiers: [.command, .option])
            Button("Tall") { target?.setRowHeight(.tall) }
                .keyboardShortcut("3", modifiers: [.command, .option])
        }

        Button("Paste YAML…") { target?.pasteYAML() }
    }

    @ViewBuilder
    private var issueMenuItems: some View {
        Button("Resolve") { issueContext?.resolve() }
            .keyboardShortcut("r", modifiers: [.command, .control])
            .disabled(issueContext?.canResolve != true)

        Button("Ignore") { issueContext?.ignore() }
            .keyboardShortcut("i", modifiers: [.command, .control])
            .disabled(issueContext?.canIgnore != true)

        Button("File GitHub Issue…") { issueContext?.fileGitHubIssue() }
            .disabled(issueContext?.canFileGitHubIssue != true)

        Button("Copy Issue Link") { issueContext?.copyLink() }
            .keyboardShortcut("c", modifiers: [.command, .shift])
            .disabled(issueContext?.canCopyLink != true)
    }

    @ViewBuilder
    private var serverMenuItems: some View {
        if let profiles = target?.enrolledProfiles, !profiles.isEmpty {
            ForEach(profiles) { profile in
                Button {
                    target?.switchServer(profile.id)
                } label: {
                    if profile.id == target?.activeServerID {
                        Label(profile.displayName, systemImage: "checkmark")
                    } else {
                        Text(profile.displayName)
                    }
                }
                .disabled(isEditMode)
            }

            Divider()
        }

        Menu("Project") {
            Button {
                projectContext?.selectProject(nil)
            } label: {
                if projectContext?.selectedProject == nil {
                    Label("All Projects", systemImage: "checkmark")
                } else {
                    Text("All Projects")
                }
            }

            if let projects = projectContext?.projects, !projects.isEmpty {
                Divider()
                ForEach(projects, id: \.self) { project in
                    Button {
                        projectContext?.selectProject(project)
                    } label: {
                        if projectContext?.selectedProject == project {
                            Label(project, systemImage: "checkmark")
                        } else {
                            Text(project)
                        }
                    }
                }
            }
        }
        .disabled(projectContext == nil)

        Divider()

        Button("Add Server…") { target?.addServer() }.disabled(target == nil)
        Button("Manage Servers…") { coordinator.openSettings(tab: .servers) }
        Button("Notification Settings…") { coordinator.openSettings(tab: .notifications) }
        Button("GitHub Integration…") { coordinator.openSettings(tab: .gitHub) }

        Divider()

        Button("Re-enroll This Mac…") { target?.reenrollThisMac() }
            .disabled(target?.isServerRevoked != true)
    }

    @ViewBuilder
    private var helpMenuItems: some View {
        Button("Observe Help") {
            #if os(macOS)
                if let url = URL(string: "https://github.com/cafecito-games/observe") {
                    NSWorkspace.shared.open(url)
                }
            #endif
        }
        Button("Keyboard Shortcuts") { coordinator.isPresentingKeyboardShortcuts = true }
            .keyboardShortcut("/", modifiers: [.command])
    }
}
