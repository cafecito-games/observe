// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

extension DashboardEditSceneController {
    // MARK: - Dirty-Gated Board Lifecycle Flows (#247)

    /// Opens the New Board modal sheet on regular-width iPad, gating through the dirty-exit
    /// decision first if an active edit session has unsaved changes.
    public func requestCreateNewBoard(
        widthMode: DashboardLayoutWidthMode,
        router: AppRouter
    ) {
        boundRouter = router
        guard Self.isEditingAvailable(for: widthMode) else {
            return
        }
        if isEditingDirty {
            setNonCloseExitDecision(.doneWithChanges(transition: .runLifecycleAction(.createNewBoard)))
            return
        }
        activeModal = .createNewBoard
    }

    /// Opens the Duplicate Board modal sheet for `entry` on regular-width iPad, gating through
    /// the dirty-exit decision first if another edit session has unsaved changes.
    public func requestDuplicateBoard(
        entry: DashboardCatalogEntry,
        widthMode: DashboardLayoutWidthMode,
        router: AppRouter,
        allowDuringActiveEditOfSameBoard: Bool = false
    ) {
        boundRouter = router
        guard Self.isEditingAvailable(for: widthMode) else {
            return
        }
        let isSameActiveBoard = activeContext?.activeCatalogID == entry.id
        if isEditingDirty, !(allowDuringActiveEditOfSameBoard && isSameActiveBoard) {
            setNonCloseExitDecision(
                .doneWithChanges(
                    transition: .runLifecycleAction(.duplicateBoard(entry.id))
                )
            )
            return
        }
        activeModal = .duplicateBoard(entry)
    }

    /// Requests deleting `entry` with source-explicit confirmation, gating through dirty-exit first.
    /// Never offered for built-in *On call*.
    public func requestDeleteBoard(
        entry: DashboardCatalogEntry,
        widthMode: DashboardLayoutWidthMode,
        router: AppRouter
    ) {
        boundRouter = router
        guard Self.isEditingAvailable(for: widthMode) else {
            return
        }
        guard DashboardLifecycleValidation.isDeleteAllowed(for: entry) else {
            entryError = DashboardLifecycleError.builtInCannotBeDeleted.localizedDescription
            return
        }
        if isEditingDirty {
            setNonCloseExitDecision(
                .doneWithChanges(
                    transition: .runLifecycleAction(.deleteBoard(entry.id))
                )
            )
            return
        }
        switch entry.source {
        case .local:
            activeModal = .deleteLocalBoard(entry)
        case .published:
            Task {
                await lifecycleController.preparePublishedDelete(
                    entry: entry,
                    hasActiveDirtyEditSession: false
                )
            }
        case .builtIn:
            break
        }
    }

    /// Requests resetting the built-in *On call* local override (offered ONLY when an override exists).
    public func requestResetOnCall(
        entry: DashboardCatalogEntry,
        widthMode: DashboardLayoutWidthMode,
        router: AppRouter
    ) {
        boundRouter = router
        guard Self.isEditingAvailable(for: widthMode) else {
            return
        }
        guard DashboardLifecycleValidation.isResetAllowed(for: entry) else {
            return
        }
        if isEditingDirty {
            setNonCloseExitDecision(
                .doneWithChanges(
                    transition: .runLifecycleAction(.resetOnCallOverride)
                )
            )
            return
        }
        activeModal = .resetOnCall(entry)
    }

    /// Completes New Board creation, dismisses the modal, selects the new LOCAL board, and opens it
    /// immediately in edit mode with the starter note widget selected.
    public func submitCreateNewBoard(
        title: String,
        storageName: String,
        acknowledgedPublishedCollision: Bool,
        router: AppRouter,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) throws {
        let result = try lifecycleController.createNewBoard(
            title: title,
            storageName: storageName,
            acknowledgedPublishedCollision: acknowledgedPublishedCollision,
            hasActiveDirtyEditSession: isEditingDirty
        )
        activeModal = nil
        if isEditing {
            teardownActiveSession(restoreShellState: false)
        }
        router.selectDashboard(result.catalogID)
        let snapshot = DashboardPreEditShellSnapshot(
            sidebarSelection: .dashboard(result.catalogID),
            selectedDashboardID: result.catalogID,
            sidebarVisibility: sidebarVisibility
        )
        installActiveSession(
            session: result.session,
            catalogID: result.catalogID,
            preEditSnapshot: snapshot,
            router: router
        )
        announce("Created board \(result.record.title)")
    }

    /// Completes lossless board duplication, persists the new unpublished LOCAL record, and opens
    /// the duplicate immediately in edit mode.
    public func submitDuplicateBoard(
        sourceEntry: DashboardCatalogEntry,
        newTitle: String,
        newStorageName: String,
        acknowledgedPublishedCollision: Bool,
        router: AppRouter,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) throws {
        let result = try lifecycleController.duplicateBoard(
            entry: sourceEntry,
            newTitle: newTitle,
            newStorageName: newStorageName,
            acknowledgedPublishedCollision: acknowledgedPublishedCollision,
            hasActiveDirtyEditSession: false
        )
        activeModal = nil
        if isEditing {
            teardownActiveSession(restoreShellState: false)
        }
        router.selectDashboard(result.catalogID)
        let snapshot = DashboardPreEditShellSnapshot(
            sidebarSelection: .dashboard(result.catalogID),
            selectedDashboardID: result.catalogID,
            sidebarVisibility: sidebarVisibility
        )
        installActiveSession(
            session: result.session,
            catalogID: result.catalogID,
            preEditSnapshot: snapshot,
            router: router
        )
        announce("Duplicated board as \(result.record.title)")
    }

    /// Confirms deleting a `.local` board by stable ID, reconciling selection if it was active.
    public func confirmDeleteLocalBoard(
        entry: DashboardCatalogEntry,
        router: AppRouter
    ) throws {
        try lifecycleController.deleteLocalBoard(
            entry: entry,
            hasActiveDirtyEditSession: isEditingDirty
        )
        activeModal = nil
        if activeContext?.activeCatalogID == entry.id {
            teardownActiveSession(restoreShellState: false)
        }
        router.reconcileSelectedDashboard(against: catalogStore)
        announce("Deleted local board \(entry.title)")
    }

    /// Confirms resetting the built-in *On call* local override, atomically revealing shipped *On call*.
    public func confirmResetOnCallOverride(entry: DashboardCatalogEntry) throws {
        let wasEditingOnCall = activeContext?.activeCatalogID == .builtInOnCall
        _ = try lifecycleController.resetOnCallOverride(
            entry: entry,
            hasActiveDirtyEditSession: isEditingDirty
        )
        activeModal = nil
        if wasEditingOnCall {
            teardownActiveSession(restoreShellState: true)
        }
        announce("Reset On call to default")
    }

    /// Dismisses any non-commit lifecycle modal sheet without mutating state.
    public func dismissActiveModal() {
        activeModal = nil
    }

    // MARK: - Internal Exit Transition Dispatcher

    internal func finishExit(transition: DashboardEditExitTransition) {
        let router = boundRouter
        let savedVisibility = activeContext?.preEditSnapshot.sidebarVisibility ?? .automatic
        teardownActiveSession(restoreShellState: true)

        guard let router else {
            return
        }
        switch transition {
        case .returnToViewer:
            break
        case .switchToEdit(let nextBoardID):
            if let nextEntry = catalogStore.entry(for: nextBoardID) {
                _ = enterEditMode(
                    entry: nextEntry,
                    widthMode: .regular,
                    router: router,
                    sidebarVisibility: savedVisibility
                )
            }
        case .runLifecycleAction(let action):
            executeDeferredLifecycleAction(action, router: router)
        case .closeWindow:
            resolvePendingWindowCloseCompletion(.proceedClose)
        }
    }

    private func executeDeferredLifecycleAction(
        _ action: DashboardPendingLifecycleAction,
        router: AppRouter
    ) {
        switch action {
        case .createNewBoard:
            activeModal = .createNewBoard
        case .duplicateBoard(let id):
            if let entry = catalogStore.entry(for: id) {
                activeModal = .duplicateBoard(entry)
            }
        case .deleteBoard(let id):
            if let entry = catalogStore.entry(for: id) {
                requestDeleteBoard(entry: entry, widthMode: .regular, router: router)
            }
        case .resetOnCallOverride:
            if let onCall = catalogStore.builtInOnCallEntry {
                requestResetOnCall(entry: onCall, widthMode: .regular, router: router)
            }
        }
    }
}
