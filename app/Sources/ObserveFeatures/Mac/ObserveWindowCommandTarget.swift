// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// High-level interaction mode of the key macOS window governing menu enablement and mode-exclusive
/// shortcut resolution (§4.3.2).
public enum ObserveWindowCommandMode: Sendable, Hashable {
    case enrollment
    case viewer
    case edit
}

/// Focused-scene actions for the `Issue` menu (`⌃⌘R`, `⌃⌘I`, File GitHub Issue…, `⇧⌘C`).
public struct ObserveIssueCommandContext: Sendable {
    public let canResolve: Bool
    public let canIgnore: Bool
    public let canFileGitHubIssue: Bool
    public let canCopyLink: Bool
    public let resolve: @MainActor @Sendable () -> Void
    public let ignore: @MainActor @Sendable () -> Void
    public let fileGitHubIssue: @MainActor @Sendable () -> Void
    public let copyLink: @MainActor @Sendable () -> Void

    public init(
        canResolve: Bool,
        canIgnore: Bool,
        canFileGitHubIssue: Bool,
        canCopyLink: Bool,
        resolve: @escaping @MainActor @Sendable () -> Void,
        ignore: @escaping @MainActor @Sendable () -> Void,
        fileGitHubIssue: @escaping @MainActor @Sendable () -> Void,
        copyLink: @escaping @MainActor @Sendable () -> Void
    ) {
        self.canResolve = canResolve
        self.canIgnore = canIgnore
        self.canFileGitHubIssue = canFileGitHubIssue
        self.canCopyLink = canCopyLink
        self.resolve = resolve
        self.ignore = ignore
        self.fileGitHubIssue = fileGitHubIssue
        self.copyLink = copyLink
    }
}

/// Focused-scene live-update pause/resume handle shared by Dashboards and Logs (`⌥⌘R`, P1).
public struct ObserveLiveUpdatesPauseAction: Sendable {
    public let isPaused: Bool
    public let toggle: @MainActor @Sendable () -> Void

    public init(isPaused: Bool, toggle: @escaping @MainActor @Sendable () -> Void) {
        self.isPaused = isPaused
        self.toggle = toggle
    }
}

/// Focused-scene project filter handle for `Server ▸ Project ▸ …`.
public struct ObserveProjectCommandContext: Sendable {
    public let projects: [String]
    public let selectedProject: String?
    public let selectProject: @MainActor @Sendable (String?) -> Void

    public init(
        projects: [String],
        selectedProject: String?,
        selectProject: @escaping @MainActor @Sendable (String?) -> Void
    ) {
        self.projects = projects
        self.selectedProject = selectedProject
        self.selectProject = selectProject
    }
}

/// Coherent per-window command target published via `.focusedSceneValue(\.observeWindowCommandTarget, ...)`
/// so `ObserveCommands` validates and dispatches every menu bar action against the key window.
@MainActor
public final class ObserveWindowCommandTarget {
    public let mode: ObserveWindowCommandMode
    public let selectedTab: ObserveTab
    public let selectedDashboardID: DashboardCatalogID
    public let canGoBack: Bool
    public let isInGlance: Bool
    public let canEnterGlance: Bool
    public let canEditDashboard: Bool
    public let activeRange: TimeRange
    public let boardDefaultRangeLabel: String?
    public let isUsingBoardDefaultRange: Bool
    public let isEditingDirty: Bool
    public let editTab: DashboardEditTab
    public let canSaveLocal: Bool
    public let canPublish: Bool
    public let canDuplicateBoard: Bool
    public let canResetOnCall: Bool
    public let canDeleteBoard: Bool
    public let enrolledProfiles: [ServerProfileSnapshot]
    public let activeServerID: String?
    public let isServerRevoked: Bool

    public let openCurrentDashboardInNewWindow: @MainActor () -> Void
    public let createNewLocalDashboard: @MainActor () -> Void
    public let selectTab: @MainActor (ObserveTab) -> Void
    public let goBack: @MainActor () -> Void
    public let selectTimeRange: @MainActor (TimeRange?) -> Void
    public let toggleGlance: @MainActor () -> Void
    public let toggleEditMode: @MainActor () -> Void
    public let saveLocal: @MainActor () -> Void
    public let publish: @MainActor () -> Void
    public let discardChanges: @MainActor () -> Void
    public let selectEditTab: @MainActor (DashboardEditTab) -> Void
    public let selectNextEditItem: @MainActor () -> Void
    public let selectPreviousEditItem: @MainActor () -> Void
    public let duplicateWidget: @MainActor () -> Void
    public let deleteWidget: @MainActor () -> Void
    public let moveWidgetLeft: @MainActor () -> Void
    public let moveWidgetRight: @MainActor () -> Void
    public let setRowHeight: @MainActor (DashboardRowHeight) -> Void
    public let pasteYAML: @MainActor () -> Void
    public let duplicateBoard: @MainActor () -> Void
    public let resetOnCall: @MainActor () -> Void
    public let deleteBoard: @MainActor () -> Void
    public let switchServer: @MainActor (String) -> Void
    public let addServer: @MainActor () -> Void
    public let reenrollThisMac: @MainActor () -> Void
    public let focusFindField: @MainActor () -> Void
    public let focusSidebarFilter: @MainActor () -> Void

    public init(
        mode: ObserveWindowCommandMode,
        selectedTab: ObserveTab,
        selectedDashboardID: DashboardCatalogID,
        canGoBack: Bool,
        isInGlance: Bool,
        canEnterGlance: Bool,
        canEditDashboard: Bool,
        activeRange: TimeRange,
        boardDefaultRangeLabel: String?,
        isUsingBoardDefaultRange: Bool,
        isEditingDirty: Bool,
        editTab: DashboardEditTab,
        canSaveLocal: Bool,
        canPublish: Bool,
        canDuplicateBoard: Bool,
        canResetOnCall: Bool,
        canDeleteBoard: Bool,
        enrolledProfiles: [ServerProfileSnapshot],
        activeServerID: String?,
        isServerRevoked: Bool,
        openCurrentDashboardInNewWindow: @escaping @MainActor () -> Void,
        createNewLocalDashboard: @escaping @MainActor () -> Void,
        selectTab: @escaping @MainActor (ObserveTab) -> Void,
        goBack: @escaping @MainActor () -> Void,
        selectTimeRange: @escaping @MainActor (TimeRange?) -> Void,
        toggleGlance: @escaping @MainActor () -> Void,
        toggleEditMode: @escaping @MainActor () -> Void,
        saveLocal: @escaping @MainActor () -> Void,
        publish: @escaping @MainActor () -> Void,
        discardChanges: @escaping @MainActor () -> Void,
        selectEditTab: @escaping @MainActor (DashboardEditTab) -> Void,
        selectNextEditItem: @escaping @MainActor () -> Void,
        selectPreviousEditItem: @escaping @MainActor () -> Void,
        duplicateWidget: @escaping @MainActor () -> Void,
        deleteWidget: @escaping @MainActor () -> Void,
        moveWidgetLeft: @escaping @MainActor () -> Void,
        moveWidgetRight: @escaping @MainActor () -> Void,
        setRowHeight: @escaping @MainActor (DashboardRowHeight) -> Void,
        pasteYAML: @escaping @MainActor () -> Void,
        duplicateBoard: @escaping @MainActor () -> Void,
        resetOnCall: @escaping @MainActor () -> Void,
        deleteBoard: @escaping @MainActor () -> Void,
        switchServer: @escaping @MainActor (String) -> Void,
        addServer: @escaping @MainActor () -> Void,
        reenrollThisMac: @escaping @MainActor () -> Void,
        focusFindField: @escaping @MainActor () -> Void,
        focusSidebarFilter: @escaping @MainActor () -> Void
    ) {
        self.mode = mode
        self.selectedTab = selectedTab
        self.selectedDashboardID = selectedDashboardID
        self.canGoBack = canGoBack
        self.isInGlance = isInGlance
        self.canEnterGlance = canEnterGlance
        self.canEditDashboard = canEditDashboard
        self.activeRange = activeRange
        self.boardDefaultRangeLabel = boardDefaultRangeLabel
        self.isUsingBoardDefaultRange = isUsingBoardDefaultRange
        self.isEditingDirty = isEditingDirty
        self.editTab = editTab
        self.canSaveLocal = canSaveLocal
        self.canPublish = canPublish
        self.canDuplicateBoard = canDuplicateBoard
        self.canResetOnCall = canResetOnCall
        self.canDeleteBoard = canDeleteBoard
        self.enrolledProfiles = enrolledProfiles
        self.activeServerID = activeServerID
        self.isServerRevoked = isServerRevoked
        self.openCurrentDashboardInNewWindow = openCurrentDashboardInNewWindow
        self.createNewLocalDashboard = createNewLocalDashboard
        self.selectTab = selectTab
        self.goBack = goBack
        self.selectTimeRange = selectTimeRange
        self.toggleGlance = toggleGlance
        self.toggleEditMode = toggleEditMode
        self.saveLocal = saveLocal
        self.publish = publish
        self.discardChanges = discardChanges
        self.selectEditTab = selectEditTab
        self.selectNextEditItem = selectNextEditItem
        self.selectPreviousEditItem = selectPreviousEditItem
        self.duplicateWidget = duplicateWidget
        self.deleteWidget = deleteWidget
        self.moveWidgetLeft = moveWidgetLeft
        self.moveWidgetRight = moveWidgetRight
        self.setRowHeight = setRowHeight
        self.pasteYAML = pasteYAML
        self.duplicateBoard = duplicateBoard
        self.resetOnCall = resetOnCall
        self.deleteBoard = deleteBoard
        self.switchServer = switchServer
        self.addServer = addServer
        self.reenrollThisMac = reenrollThisMac
        self.focusFindField = focusFindField
        self.focusSidebarFilter = focusSidebarFilter
    }

    public static func enrollment(
        activeRange: TimeRange,
        enrolledProfiles: [ServerProfileSnapshot],
        isServerRevoked: Bool,
        switchServer: @escaping @MainActor (String) -> Void
    ) -> ObserveWindowCommandTarget {
        ObserveWindowCommandTarget(
            mode: .enrollment,
            selectedTab: .dashboards,
            selectedDashboardID: .builtInOnCall,
            canGoBack: false,
            isInGlance: false,
            canEnterGlance: false,
            canEditDashboard: false,
            activeRange: activeRange,
            boardDefaultRangeLabel: nil,
            isUsingBoardDefaultRange: false,
            isEditingDirty: false,
            editTab: .board,
            canSaveLocal: false,
            canPublish: false,
            canDuplicateBoard: false,
            canResetOnCall: false,
            canDeleteBoard: false,
            enrolledProfiles: enrolledProfiles,
            activeServerID: nil,
            isServerRevoked: isServerRevoked,
            openCurrentDashboardInNewWindow: {},
            createNewLocalDashboard: {},
            selectTab: { _ in },
            goBack: {},
            selectTimeRange: { _ in },
            toggleGlance: {},
            toggleEditMode: {},
            saveLocal: {},
            publish: {},
            discardChanges: {},
            selectEditTab: { _ in },
            selectNextEditItem: {},
            selectPreviousEditItem: {},
            duplicateWidget: {},
            deleteWidget: {},
            moveWidgetLeft: {},
            moveWidgetRight: {},
            setRowHeight: { _ in },
            pasteYAML: {},
            duplicateBoard: {},
            resetOnCall: {},
            deleteBoard: {},
            switchServer: switchServer,
            addServer: {},
            reenrollThisMac: {},
            focusFindField: {},
            focusSidebarFilter: {}
        )
    }
}

private struct ObserveWindowCommandTargetKey: FocusedValueKey {
    typealias Value = ObserveWindowCommandTarget
}

private struct ObserveIssueCommandContextKey: FocusedValueKey {
    typealias Value = ObserveIssueCommandContext
}

private struct ObserveLiveUpdatesPauseActionKey: FocusedValueKey {
    typealias Value = ObserveLiveUpdatesPauseAction
}

private struct ObserveProjectCommandContextKey: FocusedValueKey {
    typealias Value = ObserveProjectCommandContext
}

extension FocusedValues {
    public var observeWindowCommandTarget: ObserveWindowCommandTarget? {
        get { self[ObserveWindowCommandTargetKey.self] }
        set { self[ObserveWindowCommandTargetKey.self] = newValue }
    }

    public var observeIssueCommandContext: ObserveIssueCommandContext? {
        get { self[ObserveIssueCommandContextKey.self] }
        set { self[ObserveIssueCommandContextKey.self] = newValue }
    }

    public var observeLiveUpdatesPause: ObserveLiveUpdatesPauseAction? {
        get { self[ObserveLiveUpdatesPauseActionKey.self] }
        set { self[ObserveLiveUpdatesPauseActionKey.self] = newValue }
    }

    public var observeProjectCommandContext: ObserveProjectCommandContext? {
        get { self[ObserveProjectCommandContextKey.self] }
        set { self[ObserveProjectCommandContextKey.self] = newValue }
    }
}
