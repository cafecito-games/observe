// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

extension DashboardEditSceneController {
    // MARK: - Keyboard Commands & Layered Escape

    /// Handles scene-level edit keyboard shortcuts with strict layered Escape precedence:
    /// 1. Cancel active canvas drag or divider resize first.
    /// 2. Dismiss active Paste YAML, commit modal, or lifecycle modal next.
    /// 3. Otherwise request Done (exiting immediately when clean or prompting when dirty).
    @discardableResult
    public func handleCommand(
        _ command: DashboardEditShellCommand,
        widthMode: DashboardLayoutWidthMode,
        selectedEntry: DashboardCatalogEntry?,
        router: AppRouter,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) -> Bool {
        switch command {
        case .enterEdit, .newBoard, .duplicateBoard:
            return handleLifecycleOrEntryCommand(
                command,
                widthMode: widthMode,
                selectedEntry: selectedEntry,
                router: router,
                sidebarVisibility: sidebarVisibility
            )
        case .done, .discard, .saveLocal, .publish:
            return handleCommitOrExitCommand(command)
        case .selectBoardTab, .selectYAMLTab, .selectNextEntity, .selectPreviousEntity:
            return handleNavigationCommand(command)
        case .escape:
            return handleEscape()
        }
    }

    private func handleLifecycleOrEntryCommand(
        _ command: DashboardEditShellCommand,
        widthMode: DashboardLayoutWidthMode,
        selectedEntry: DashboardCatalogEntry?,
        router: AppRouter,
        sidebarVisibility: NavigationSplitViewVisibility
    ) -> Bool {
        guard Self.isEditingAvailable(for: widthMode) else { return false }
        switch command {
        case .enterEdit:
            guard let selectedEntry else { return false }
            return enterEditMode(
                entry: selectedEntry,
                widthMode: widthMode,
                router: router,
                sidebarVisibility: sidebarVisibility
            )
        case .newBoard:
            requestCreateNewBoard(widthMode: widthMode, router: router)
            return true
        case .duplicateBoard:
            guard let selectedEntry else { return false }
            requestDuplicateBoard(entry: selectedEntry, widthMode: widthMode, router: router)
            return true
        default:
            return false
        }
    }

    private func handleCommitOrExitCommand(_ command: DashboardEditShellCommand) -> Bool {
        guard let context = activeContext else { return false }
        switch command {
        case .done:
            requestDone()
            return true
        case .discard:
            requestDiscard()
            return true
        case .saveLocal:
            return context.commitController.saveLocal(
                uncommittedControlErrors: context.uncommittedControlErrors
            )
        case .publish:
            Task {
                await context.commitController.beginPublish(
                    uncommittedControlErrors: context.uncommittedControlErrors
                )
            }
            return true
        default:
            return false
        }
    }

    private func handleNavigationCommand(_ command: DashboardEditShellCommand) -> Bool {
        guard isEditing else { return false }
        switch command {
        case .selectBoardTab:
            selectTab(.board)
            return true
        case .selectYAMLTab:
            selectTab(.yaml)
            return true
        case .selectNextEntity:
            return navigateSelection(delta: 1) != nil
        case .selectPreviousEntity:
            return navigateSelection(delta: -1) != nil
        default:
            return false
        }
    }

    private func handleEscape() -> Bool {
        guard let context = activeContext else {
            if activeModal != nil {
                activeModal = nil
                return true
            }
            if lifecycleController.publishedDeletePhase != .idle {
                lifecycleController.cancelPendingDelete()
                return true
            }
            return false
        }

        let hasActiveGesture =
            context.canvasController.activeDragPayload != nil
            || context.canvasController.activeDividerResize != nil
        if hasActiveGesture {
            context.canvasController.cancelActiveDrag()
            context.canvasController.cancelDividerResize()
            return true
        }

        if activePasteYAMLController != nil {
            dismissPasteYAMLSheet()
            return true
        }
        if context.commitController.phase.hasPresentedModal {
            context.commitController.dismissModalOrBanner()
            return true
        }
        if pendingExitDecision != nil {
            pendingExitDecision = nil
            return true
        }
        if activeModal != nil {
            activeModal = nil
            return true
        }

        requestDone()
        return true
    }
}
