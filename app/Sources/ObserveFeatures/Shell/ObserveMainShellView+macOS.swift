// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

#if os(macOS)
    import AppKit

    /// Shared trailing macOS toolbar server switcher menu (Group C per §4.2.2, visible when ≥ 2 servers).
    @MainActor
    internal struct ObserveMacServerSwitcherMenu: View {
        let context: ObserveShellContext
        let coordinator: ObserveMacAppCoordinator

        init(context: ObserveShellContext, coordinator: ObserveMacAppCoordinator = .shared) {
            self.context = context
            self.coordinator = coordinator
        }

        var body: some View {
            Menu {
                ForEach(context.shellStore.enrolledProfiles) { profile in
                    Button {
                        Task { await context.shellStore.switchServer(to: profile.id) }
                    } label: {
                        if profile.id == context.activeServer.id {
                            Label(profile.displayName, systemImage: "checkmark")
                        } else {
                            Text(profile.displayName)
                        }
                    }
                }

                Divider()

                Button("Add Server…") {
                    context.shellStore.presentAddServerSheet()
                }

                Button("Manage Servers…") {
                    coordinator.openSettings(tab: .servers)
                }
            } label: {
                Label(context.activeServer.displayName, systemImage: "server.rack")
                    .labelStyle(.titleAndIcon)
            }
            .help("Switch Server")
        }
    }

    /// Reusable trailing toolbar content placing the macOS server switcher in the last group (§4.2.2).
    @MainActor
    internal struct ObserveMacServerSwitcherToolbarContent: ToolbarContent {
        let context: ObserveShellContext

        var body: some ToolbarContent {
            if context.shellStore.enrolledProfiles.count >= 2 {
                ToolbarSpacer(.fixed)
                ToolbarItem(placement: .primaryAction) {
                    ObserveMacServerSwitcherMenu(context: context)
                }
            }
        }
    }

    extension ObserveAdaptiveShellContentView {
        internal var macServerSwitcherMenu: some View {
            ObserveMacServerSwitcherMenu(context: context, coordinator: macCoordinator ?? .shared)
        }

        internal func makeWindowCommandTarget() -> ObserveWindowCommandTarget {
            let editContext = editSceneController.activeContext
            let selectedEntry = context.dashboardSession.catalogStore.entry(for: router.selectedDashboardID)
            let activeBoardStore = resolvedActiveBoardStore()
            let rangeInfo = resolvedCommandRangeInfo(for: activeBoardStore)
            let editFlags = resolvedEditCommandFlags(
                editContext: editContext,
                selectedEntry: selectedEntry,
                activeBoardStore: activeBoardStore
            )
            return buildWindowCommandTarget(
                editContext: editContext,
                selectedEntry: selectedEntry,
                activeBoardStore: activeBoardStore,
                rangeInfo: rangeInfo,
                editFlags: editFlags
            )
        }

        private func buildWindowCommandTarget(
            editContext: DashboardActiveEditContext?,
            selectedEntry: DashboardCatalogEntry?,
            activeBoardStore: DashboardStore?,
            rangeInfo: CommandRangeInfo,
            editFlags: EditCommandFlags
        ) -> ObserveWindowCommandTarget {
            ObserveWindowCommandTarget(
                mode: editContext != nil ? .edit : .viewer,
                selectedTab: router.selectedTab,
                selectedDashboardID: router.selectedDashboardID,
                canGoBack: !router.regularDetailPath.isEmpty,
                isInGlance: context.dashboardSession.glanceController.isPresented,
                canEnterGlance: editFlags.canEnterGlance,
                canEditDashboard: editFlags.canEditDashboard,
                activeRange: rangeInfo.effectiveRange,
                boardDefaultRangeLabel: rangeInfo.boardDefaultLabel,
                isUsingBoardDefaultRange: rangeInfo.isUsingBoardDefault,
                isEditingDirty: editContext?.session.isDirty == true,
                editTab: editContext?.activeTab ?? .board,
                canSaveLocal: editFlags.canSaveLocal,
                canPublish: editFlags.canPublish,
                canDuplicateBoard: editFlags.canDuplicateBoard,
                canResetOnCall: editFlags.canResetOnCall,
                canDeleteBoard: editFlags.canDeleteBoard,
                enrolledProfiles: context.shellStore.enrolledProfiles,
                activeServerID: context.activeServer.id,
                isServerRevoked: false,
                openCurrentDashboardInNewWindow: openCurrentDestinationInNewWindow,
                createNewLocalDashboard: createNewLocalBoardCommand,
                selectTab: selectNavigationTab,
                goBack: popDetailRoute,
                selectTimeRange: { applyTimeRangeCommand($0, boardStore: activeBoardStore) },
                toggleGlance: { toggleGlanceCommand(boardStore: activeBoardStore) },
                toggleEditMode: { toggleEditModeCommand(isEditing: editContext != nil, selectedEntry: selectedEntry) },
                saveLocal: { dispatchEditCommand(.saveLocal, selectedEntry: selectedEntry) },
                publish: { dispatchEditCommand(.publish, selectedEntry: selectedEntry) },
                discardChanges: { dispatchEditCommand(.discard, selectedEntry: selectedEntry) },
                selectEditTab: { editSceneController.selectTab($0) },
                selectNextEditItem: { _ = editSceneController.navigateSelection(delta: 1) },
                selectPreviousEditItem: { _ = editSceneController.navigateSelection(delta: -1) },
                duplicateWidget: { dispatchCanvasCommand(.duplicateSelectedWidget) },
                deleteWidget: { dispatchCanvasCommand(.deleteSelectedEntity) },
                moveWidgetLeft: { dispatchCanvasCommand(.shrinkLeadingOrSelectedWidget) },
                moveWidgetRight: { dispatchCanvasCommand(.widenLeadingOrSelectedWidget) },
                setRowHeight: { dispatchCanvasCommand(.setSelectedRowHeight($0)) },
                pasteYAML: { editSceneController.openPasteYAMLSheet() },
                duplicateBoard: { requestDuplicateCommand(selectedEntry: selectedEntry) },
                resetOnCall: { requestResetCommand(selectedEntry: selectedEntry) },
                deleteBoard: { requestDeleteCommand(selectedEntry: selectedEntry) },
                switchServer: switchServerCommand,
                addServer: presentAddServerCommand,
                reenrollThisMac: presentAddServerCommand,
                focusFindField: focusToolbarSearchInKeyWindow,
                focusSidebarFilter: focusSidebarFilterCommand
            )
        }

        private func createNewLocalBoardCommand() {
            editSceneController.requestCreateNewBoard(widthMode: .regular, router: router)
        }

        private func switchServerCommand(_ serverID: String) {
            Task { await context.shellStore.switchServer(to: serverID) }
        }

        private func presentAddServerCommand() {
            context.shellStore.presentAddServerSheet()
        }

        private func focusSidebarFilterCommand() {
            sidebarFilterFocusTrigger += 1
        }

        private struct CommandRangeInfo {
            let effectiveRange: TimeRange
            let boardDefaultLabel: String?
            let isUsingBoardDefault: Bool
        }

        private struct EditCommandFlags {
            let canEnterGlance: Bool
            let canEditDashboard: Bool
            let canSaveLocal: Bool
            let canPublish: Bool
            let canDuplicateBoard: Bool
            let canResetOnCall: Bool
            let canDeleteBoard: Bool
        }

        private func resolvedActiveBoardStore() -> DashboardStore? {
            guard router.selectedTab == .dashboards else {
                return nil
            }
            return context.dashboardSession.existingBoardStore(for: router.selectedDashboardID)
        }

        private func resolvedCommandRangeInfo(for boardStore: DashboardStore?) -> CommandRangeInfo {
            let isDashboards = router.selectedTab == .dashboards
            let rawDefault = boardStore?.activeDocument?.range
                .trimmingCharacters(in: .whitespacesAndNewlines)
            let defaultLabel: String? =
                isDashboards
                ? (rawDefault?.isEmpty == false ? rawDefault : DashboardDocument.defaultRange)
                : nil
            let effectiveRange =
                boardStore?.viewerState.rangeOverride
                ?? boardStore?.plan?.resolvedRange
                ?? context.timeRange
            let isDefault = isDashboards && boardStore?.viewerState.rangeOverride == nil
            return CommandRangeInfo(
                effectiveRange: effectiveRange,
                boardDefaultLabel: defaultLabel,
                isUsingBoardDefault: isDefault
            )
        }

        private func resolvedEditCommandFlags(
            editContext: DashboardActiveEditContext?,
            selectedEntry: DashboardCatalogEntry?,
            activeBoardStore: DashboardStore?
        ) -> EditCommandFlags {
            let isDashboards = router.selectedTab == .dashboards
            let hasDocument = activeBoardStore?.activeDocument != nil
            let isBusy = editContext?.commitController.phase.isBusy == true
            let canCommit = editContext?.canCommitLocally == true && !isBusy
            let canPublishSource = editContext?.commitController.isPublishSupportedForCurrentSource == true
            return EditCommandFlags(
                canEnterGlance: isDashboards && hasDocument,
                canEditDashboard: isDashboards && hasDocument && selectedEntry != nil,
                canSaveLocal: canCommit,
                canPublish: canCommit && canPublishSource,
                canDuplicateBoard: isDashboards && selectedEntry != nil,
                canResetOnCall: selectedEntry.map(DashboardLifecycleValidation.isResetAllowed) == true,
                canDeleteBoard: selectedEntry.map(DashboardLifecycleValidation.isDeleteAllowed) == true
            )
        }

        private func openCurrentDestinationInNewWindow() {
            let route = ObserveWindowRoute(
                serverID: context.activeServer.id,
                destination: ObserveWindowDestination(sidebarSelection: router.sidebarSelection)
            )
            openWindow(id: "main", value: route)
        }

        private func selectNavigationTab(_ tab: ObserveTab) {
            if tab == .dashboards {
                router.applySidebarSelection(.dashboard(router.selectedDashboardID))
            } else {
                router.applySidebarSelection(.explore(tab))
            }
        }

        private func popDetailRoute() {
            var path = router.regularDetailPath
            guard !path.isEmpty else { return }
            path.removeLast()
            router.applyRegularDetailPath(path)
        }

        private func applyTimeRangeCommand(_ newRange: TimeRange?, boardStore: DashboardStore?) {
            if router.selectedTab == .dashboards, let boardStore {
                boardStore.setRangeOverride(newRange)
            }
            if let newRange {
                context.setTimeRange(newRange)
            }
        }

        private func toggleGlanceCommand(boardStore: DashboardStore?) {
            let glanceController = context.dashboardSession.glanceController
            if glanceController.isPresented {
                glanceController.exit(reason: .userClose)
            } else if let boardStore {
                _ = glanceController.enter(store: boardStore, widthMode: .regular)
            }
        }

        private func toggleEditModeCommand(isEditing: Bool, selectedEntry: DashboardCatalogEntry?) {
            if isEditing {
                editSceneController.requestDone()
            } else if let selectedEntry {
                _ = editSceneController.enterEditMode(
                    entry: selectedEntry,
                    widthMode: .regular,
                    router: router,
                    sidebarVisibility: splitViewVisibility
                )
            }
        }

        private func dispatchEditCommand(
            _ command: DashboardEditShellCommand,
            selectedEntry: DashboardCatalogEntry?
        ) {
            _ = editSceneController.handleCommand(
                command,
                widthMode: .regular,
                selectedEntry: selectedEntry,
                router: router
            )
        }

        private func dispatchCanvasCommand(_ command: DashboardCanvasKeyboardCommand) {
            _ = editSceneController.activeContext?.canvasController.handleKeyboardCommand(command)
        }

        private func requestDuplicateCommand(selectedEntry: DashboardCatalogEntry?) {
            guard let selectedEntry else { return }
            editSceneController.requestDuplicateBoard(
                entry: selectedEntry,
                widthMode: .regular,
                router: router
            )
        }

        private func requestResetCommand(selectedEntry: DashboardCatalogEntry?) {
            guard let selectedEntry else { return }
            editSceneController.requestResetOnCall(
                entry: selectedEntry,
                widthMode: .regular,
                router: router
            )
        }

        private func requestDeleteCommand(selectedEntry: DashboardCatalogEntry?) {
            guard let selectedEntry else { return }
            editSceneController.requestDeleteBoard(
                entry: selectedEntry,
                widthMode: .regular,
                router: router
            )
        }

        private func focusToolbarSearchInKeyWindow() {
            guard let items = NSApp?.keyWindow?.toolbar?.items else {
                return
            }
            for item in items {
                if let searchItem = item as? NSSearchToolbarItem {
                    searchItem.beginSearchInteraction()
                    searchItem.searchField.selectText(nil)
                    return
                }
            }
        }
    }
#endif
