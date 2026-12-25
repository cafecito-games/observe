// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

extension DashboardEditSceneController {
    // MARK: - Exit Rules (Done & Discard)

    /// Requests exiting edit mode. Exits immediately when clean (zero writes); prompts Keep Editing,
    /// Save on This iPad, or Discard when dirty (never publishes implicitly).
    public func requestDone() {
        guard let context = activeContext else { return }
        if !context.session.isDirty {
            finishExit(transition: .returnToViewer)
            return
        }
        setNonCloseExitDecision(.doneWithChanges(transition: .returnToViewer))
    }

    /// Requests discarding unsaved changes. Exits immediately when clean; confirms when dirty.
    public func requestDiscard() {
        guard let context = activeContext else { return }
        if !context.session.isDirty {
            finishExit(transition: .returnToViewer)
            return
        }
        setNonCloseExitDecision(.discardConfirmation)
    }

    /// Dismisses the dirty-exit or discard prompt and remains in edit mode.
    public func chooseKeepEditing() {
        pendingExitDecision = nil
        resolvePendingWindowCloseCompletion(.cancelled)
    }

    /// Resolves a dirty Done prompt by explicitly saving locally to this device first (never publishing),
    /// exiting only if Save Local succeeds.
    public func chooseSaveLocalAndExit() {
        guard let context = activeContext else {
            pendingExitDecision = nil
            resolvePendingWindowCloseCompletion(.proceedClose)
            return
        }
        let transition = pendingTransitionFromExitDecision()
        pendingExitDecision = nil

        guard
            context.commitController.saveLocal(
                uncommittedControlErrors: context.uncommittedControlErrors
            )
        else {
            resolvePendingWindowCloseCompletion(.cancelled)
            return
        }
        finishExit(transition: transition)
    }

    /// Resolves a dirty Done prompt or Discard confirmation by atomically restoring the baseline
    /// and exiting (or completing the pending transition).
    public func chooseDiscardAndExit() {
        guard let context = activeContext else {
            pendingExitDecision = nil
            resolvePendingWindowCloseCompletion(.proceedClose)
            return
        }
        let transition = pendingTransitionFromExitDecision()
        pendingExitDecision = nil
        context.session.discard()
        context.uncommittedControlErrors.removeAll()
        context.findingNavigator.clear()
        announce("Discarded unsaved changes")
        finishExit(transition: transition)
    }

    /// Confirms Discard when invoked from the Discard confirmation dialog.
    public func confirmDiscard() {
        chooseDiscardAndExit()
    }

    // MARK: - Scene Phase, Width Transitions & Teardown

    /// Handles split-view/Slide Over width transitions without discarding in-memory edits.
    public func handleWidthModeChange(_ nextWidthMode: DashboardLayoutWidthMode) {
        guard activeContext != nil else {
            isCompactWidthPaused = false
            return
        }
        switch nextWidthMode {
        case .compact:
            if !isCompactWidthPaused {
                isCompactWidthPaused = true
                activeContext?.canvasController.cancelActiveDrag()
                activeContext?.canvasController.cancelDividerResize()
                announce("Editing paused while in compact width. Unsaved changes are preserved.")
            }
        case .regular:
            if isCompactWidthPaused {
                isCompactWidthPaused = false
                if let context = activeContext {
                    context.previewController.scheduleBoardCanvasSync(for: context.session)
                }
                announce("Resumed dashboard editing")
            }
        }
    }

    /// Retains the in-memory edit session across inactive/active transitions while cancelling
    /// transient drags/dividers and stopping preview/stream work when backgrounded.
    public func handleScenePhaseChange(_ phase: ScenePhase) {
        guard let context = activeContext else { return }
        context.canvasController.handleScenePhaseChange(phase)
        switch phase {
        case .background:
            context.previewController.stop()
        case .inactive:
            break
        case .active:
            if !isCompactWidthPaused {
                context.previewController.scheduleBoardCanvasSync(for: context.session)
            }
        @unknown default:
            break
        }
    }

    /// Idempotent teardown cancelling all derived async tasks (commit, Paste YAML, preview
    /// debounce, Stage 3 unary tasks and SSE log streams) without modifying the document.
    public func teardownActiveSession(restoreShellState: Bool = true) {
        sessionGeneration &+= 1
        pendingExitDecision = nil
        activePasteYAMLController?.cancel()
        activePasteYAMLController = nil
        isCompactWidthPaused = false
        lastAnnouncedBlockingIssueCount = 0

        guard let context = activeContext else {
            resolvePendingWindowCloseCompletion(.proceedClose)
            return
        }
        let initialCatalogID = context.initialCatalogID
        let targetCatalogID = context.activeCatalogID
        let preEditSnapshot = context.preEditSnapshot

        context.canvasController.cancelActiveDrag()
        context.canvasController.cancelDividerResize()
        context.commitController.cancelAllWork()
        context.previewController.stop()
        activeContext = nil
        onReleaseEditLock?()

        if restoreShellState, let router = boundRouter {
            restorePreEditNavigation(
                snapshot: preEditSnapshot,
                initialCatalogID: initialCatalogID,
                activeCatalogID: targetCatalogID,
                router: router
            )
        }
        announce("Exited edit mode")
        resolvePendingWindowCloseCompletion(.proceedClose)
    }

    /// Tears down both edit mode and any pending lifecycle deletes on server switch or disposal.
    public func dispose() {
        teardownActiveSession(restoreShellState: false)
        activeModal = nil
        lifecycleController.cancelPendingDelete()
    }

    // MARK: - Internal Session Installation & VoiceOver Helpers

    internal func installActiveSession(
        session: DashboardEditSession,
        catalogID: DashboardCatalogID,
        preEditSnapshot: DashboardPreEditShellSnapshot,
        router: AppRouter
    ) {
        sessionGeneration &+= 1
        let generation = sessionGeneration
        entryError = nil
        pendingExitDecision = nil
        isCompactWidthPaused = false

        let canvasController = DashboardCanvasEditController(session: session)
        let yamlController = DashboardYAMLProjectionController(session: session)
        let findingNavigator = DashboardValidationFindingNavigator()
        let previewController = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            catalogStore: catalogStore,
            rendererRegistry: rendererRegistry
        )
        let commitController = DashboardCommitController(
            session: session,
            activeCatalogID: catalogID,
            catalogStore: catalogStore,
            dashboardService: services.dashboards,
            findingNavigator: findingNavigator,
            onReenrollmentRequired: onReenrollmentRequired,
            onCatalogSelectionUpdated: { [weak self, weak router] updatedID in
                guard let self, self.sessionGeneration == generation else { return }
                router?.selectDashboard(updatedID)
            },
            onAnnouncement: { [weak self] message in
                guard let self, self.sessionGeneration == generation else { return }
                self.announce(message)
            }
        )

        let context = DashboardActiveEditContext(
            generation: generation,
            initialCatalogID: catalogID,
            session: session,
            canvasController: canvasController,
            yamlProjectionController: yamlController,
            findingNavigator: findingNavigator,
            previewController: previewController,
            commitController: commitController,
            preEditSnapshot: preEditSnapshot
        )
        activeContext = context
        lastAnnouncedBlockingIssueCount = context.blockingLocalIssueCount
        previewController.scheduleBoardCanvasSync(for: session)
        announce("Editing \(session.draft.title)")
    }

    internal func announce(_ message: String) {
        lastAccessibilityAnnouncement = message
        accessibilityAnnouncements.append(message)
        announcer.announce(message)
    }

    internal func announceValidationCountIfChanged(in context: DashboardActiveEditContext) {
        let count = context.blockingLocalIssueCount
        guard count != lastAnnouncedBlockingIssueCount else { return }
        lastAnnouncedBlockingIssueCount = count
        if count == 0 {
            announce("Validation issues resolved")
        } else if count == 1 {
            announce("1 validation issue")
        } else {
            announce("\(count) validation issues")
        }
    }

    internal func announceSelection(_ selection: DashboardEditSelection, in session: DashboardEditSession) {
        switch selection {
        case .board:
            announce("Selected board settings")
        case .section(let id):
            announce("Selected section \(session.section(id: id)?.title ?? "section")")
        case .row:
            announce("Selected row")
        case .widget(let id):
            let label = session.widget(id: id).map(DashboardWidgetPaletteCatalog.displayTitle(for:)) ?? "widget"
            announce("Selected \(label)")
        case .variable(let id):
            announce("Selected variable \(session.variable(id: id)?.name ?? "variable")")
        case .namedQuery(let id):
            announce("Selected query \(session.namedQuery(id: id)?.name ?? "query")")
        case .namedFormula(let id):
            announce("Selected formula \(session.namedFormula(id: id)?.name ?? "formula")")
        }
    }

    internal func orderedSelections(in draft: DashboardDocumentDraft) -> [DashboardEditSelection] {
        var result: [DashboardEditSelection] = [.board]
        for section in draft.sections {
            result.append(.section(section.id))
            for row in section.rows {
                result.append(.row(row.id))
                result.append(contentsOf: row.widgets.map { .widget($0.id) })
            }
        }
        result.append(contentsOf: draft.variables.map { .variable($0.id) })
        result.append(contentsOf: draft.queries.map { .namedQuery($0.id) })
        result.append(contentsOf: draft.formulas.map { .namedFormula($0.id) })
        return result
    }

    private func pendingTransitionFromExitDecision() -> DashboardEditExitTransition {
        if case .doneWithChanges(let pendingTransition) = pendingExitDecision {
            return pendingTransition
        }
        return .returnToViewer
    }

    private func restorePreEditNavigation(
        snapshot: DashboardPreEditShellSnapshot,
        initialCatalogID: DashboardCatalogID,
        activeCatalogID: DashboardCatalogID,
        router: AppRouter
    ) {
        restoredSidebarVisibility = snapshot.sidebarVisibility
        let didTransitionSourceIdentity = activeCatalogID != initialCatalogID
        if didTransitionSourceIdentity, catalogStore.entry(for: activeCatalogID) != nil {
            router.selectDashboard(activeCatalogID)
            return
        }
        router.selectedDashboardID = snapshot.selectedDashboardID
        router.applySidebarSelection(snapshot.sidebarSelection)
        router.reconcileSelectedDashboard(against: catalogStore)
    }
}
