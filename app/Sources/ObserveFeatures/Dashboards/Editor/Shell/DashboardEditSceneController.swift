// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftUI

/// `@MainActor @Observable` scene-scoped owner of the iPad dashboard edit-mode lifecycle (`#245`),
/// enforcing at most one active edit session per scene, strict regular-width iPad entry boundaries,
/// dirty-exit decisions, Board/YAML tab persistence, generation-guarded async teardown, keyboard
/// shortcuts, VoiceOver announcements, and exact restoration of the Stage 3 navigation shell.
@MainActor
@Observable
public final class DashboardEditSceneController {
    public let catalogStore: DashboardCatalogStore
    public let lifecycleController: DashboardLifecycleController

    /// Active edit-mode authoring context, or `nil` when viewing read-only in Stage 3.
    public internal(set) var activeContext: DashboardActiveEditContext?
    /// Active dirty-exit or discard confirmation prompt.
    public internal(set) var pendingExitDecision: DashboardEditExitDecision?
    /// Active board lifecycle modal sheet (New Board, Duplicate, Delete Local, Reset On call).
    public internal(set) var activeModal: DashboardEditSceneModal?
    /// Active Paste YAML sheet controller when open from the YAML tab.
    public internal(set) var activePasteYAMLController: DashboardPasteYAMLController?
    /// `true` when an active edit session is preserved behind a compact-width pause cover.
    public internal(set) var isCompactWidthPaused: Bool = false
    /// Non-destructive entry failure surfaced when a selected board cannot open losslessly.
    public internal(set) var entryError: String?
    /// Conflict surfaced when another macOS window is already editing this board (§4.1.4).
    public internal(set) var editLockConflict: ObserveEditLockConflict?
    /// Restored Stage 3 sidebar visibility applied when exiting edit mode.
    public internal(set) var restoredSidebarVisibility: NavigationSplitViewVisibility?
    /// Most recent VoiceOver announcement emitted by this edit scene controller.
    public internal(set) var lastAccessibilityAnnouncement: String?
    /// Ordered history of VoiceOver announcements emitted in this controller's lifetime.
    public internal(set) var accessibilityAnnouncements: [String] = []

    /// Optional multi-window edit-lock validator injected by ``ObserveMacAppCoordinator``.
    @ObservationIgnored
    public var editLockValidator: (@MainActor (DashboardCatalogID, String) -> ObserveEditLockConflict?)?
    /// Optional edit-lock release hook invoked when exiting edit mode.
    @ObservationIgnored
    public var onReleaseEditLock: (@MainActor () -> Void)?
    /// Optional window-focus callback invoked by the edit-lock conflict alert's `[Show Window]` button.
    @ObservationIgnored
    public var onFocusEditLockOwner: (@MainActor (UUID) -> Void)?
    @ObservationIgnored
    internal var pendingWindowCloseCompletion: (@MainActor (DashboardEditWindowCloseOutcome) -> Void)?

    @ObservationIgnored
    internal let services: ObserveServiceContainer
    @ObservationIgnored
    internal let rendererRegistry: DashboardWidgetRendererRegistry
    @ObservationIgnored
    internal let announcer: any DashboardAccessibilityAnnouncing
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    internal var sessionGeneration: UInt64 = 0
    @ObservationIgnored
    internal var lastAnnouncedBlockingIssueCount: Int = 0
    @ObservationIgnored
    internal weak var boundRouter: AppRouter?

    public init(
        catalogStore: DashboardCatalogStore,
        services: ObserveServiceContainer,
        rendererRegistry: DashboardWidgetRendererRegistry = .default,
        announcer: (any DashboardAccessibilityAnnouncing)? = nil,
        makeStableLocalID: @escaping @Sendable () -> String = { UUID().uuidString.lowercased() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.catalogStore = catalogStore
        self.services = services
        self.rendererRegistry = rendererRegistry
        self.announcer = announcer ?? SystemDashboardAccessibilityAnnouncer.makeDefault()
        self.onReenrollmentRequired = onReenrollmentRequired
        self.lifecycleController = DashboardLifecycleController(
            catalogStore: catalogStore,
            dashboardService: services.dashboards,
            makeStableLocalID: makeStableLocalID,
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    /// `true` whenever this scene currently owns an active edit session.
    public var isEditing: Bool {
        activeContext != nil
    }

    /// `true` when the active edit session has unsaved modifications.
    public var isEditingDirty: Bool {
        activeContext?.session.isDirty == true
    }

    /// Reports whether editing controls and edit entry are allowed for `widthMode`.
    /// Always `false` on compact/iPhone width.
    public nonisolated static func isEditingAvailable(for widthMode: DashboardLayoutWidthMode) -> Bool {
        widthMode == .regular
    }

    /// Reports whether an edit deep link should open edit mode for `widthMode`.
    /// Compact/iPhone ALWAYS opens the read-only viewer only.
    public nonisolated static func allowsEditDeepLink(for widthMode: DashboardLayoutWidthMode) -> Bool {
        widthMode == .regular
    }

    // MARK: - Edit Mode Entry

    /// Attempts to open `entry` in iPad edit mode.
    /// Fails closed on compact width, on unhydrated/corrupt boards, or when another dirty edit
    /// session is already active (routing through the dirty-exit decision first).
    @discardableResult
    public func enterEditMode(
        entry: DashboardCatalogEntry,
        widthMode: DashboardLayoutWidthMode,
        router: AppRouter,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) -> Bool {
        boundRouter = router
        guard Self.isEditingAvailable(for: widthMode) else { return false }

        if let existing = activeContext {
            if existing.activeCatalogID == entry.id { return true }
            if existing.session.isDirty {
                setNonCloseExitDecision(.doneWithChanges(transition: .switchToEdit(entry.id)))
                return false
            }
            teardownActiveSession(restoreShellState: false)
        }

        if let conflict = editLockValidator?(entry.id, entry.title) {
            editLockConflict = conflict
            return false
        }

        let session: DashboardEditSession
        do {
            session = try DashboardEditSession(catalogEntry: entry)
        } catch {
            onReleaseEditLock?()
            entryError = error.localizedDescription
            return false
        }

        let snapshot = DashboardPreEditShellSnapshot(
            sidebarSelection: router.sidebarSelection,
            selectedDashboardID: router.selectedDashboardID,
            sidebarVisibility: sidebarVisibility
        )
        installActiveSession(
            session: session,
            catalogID: entry.id,
            preEditSnapshot: snapshot,
            router: router
        )
        return true
    }

    /// Clears the transient edit-entry load error.
    public func clearEntryError() {
        entryError = nil
    }

    /// Clears any presented multi-window edit-lock conflict alert.
    public func clearEditLockConflict() {
        editLockConflict = nil
    }

    /// Brings the window currently holding the edit lock to the front and clears the alert.
    public func focusEditLockOwnerWindow() {
        guard let conflict = editLockConflict else {
            return
        }
        editLockConflict = nil
        onFocusEditLockOwner?(conflict.ownerWindowID)
    }

    /// Presents the window-modal dirty-draft decision sheet for `⌘W` / `⌘Q` on macOS (§4.1.4).
    public func requestWindowCloseDecision(
        completion: @escaping @MainActor (DashboardEditWindowCloseOutcome) -> Void
    ) {
        guard let context = activeContext, context.session.isDirty else {
            resolvePendingWindowCloseCompletion(.proceedClose)
            completion(.proceedClose)
            return
        }
        if let previousCompletion = pendingWindowCloseCompletion {
            pendingWindowCloseCompletion = { outcome in
                previousCompletion(outcome)
                completion(outcome)
            }
        } else {
            pendingWindowCloseCompletion = completion
        }
        pendingExitDecision = .doneWithChanges(transition: .closeWindow)
    }

    /// Captures, clears, and invokes any pending window-close / quit continuation at most once.
    internal func resolvePendingWindowCloseCompletion(_ outcome: DashboardEditWindowCloseOutcome) {
        let closeCompletion = pendingWindowCloseCompletion
        pendingWindowCloseCompletion = nil
        closeCompletion?(outcome)
    }

    /// Presents a non-close exit decision while cancelling any superseded window-close continuation
    /// so `.terminateLater` quit flows can never be stranded.
    internal func setNonCloseExitDecision(_ decision: DashboardEditExitDecision) {
        resolvePendingWindowCloseCompletion(.cancelled)
        pendingExitDecision = decision
    }

    // MARK: - Board / YAML Tab Switching & Paste YAML

    /// Switches between the `Board` canvas and read-only `YAML` projection while preserving
    /// selection and canvas scroll offset.
    public func selectTab(_ tab: DashboardEditTab) {
        guard let context = activeContext, context.activeTab != tab else { return }
        context.activeTab = tab
        announce(tab == .board ? "Board tab" : "YAML tab")
    }

    /// Opens the atomic Paste YAML modal sheet bound to the active edit session.
    public func openPasteYAMLSheet(initialText: String = "") {
        guard let context = activeContext else { return }
        activePasteYAMLController = DashboardPasteYAMLController(
            session: context.session,
            dashboardService: services.dashboards,
            initialText: initialText
        )
    }

    /// Dismisses the Paste YAML sheet and cancels any in-flight validation without mutating the draft.
    public func dismissPasteYAMLSheet() {
        activePasteYAMLController?.cancel()
        activePasteYAMLController = nil
    }

    /// Handles completion of an atomic Paste YAML replacement.
    public func handlePasteYAMLReplaced() {
        activePasteYAMLController?.cancel()
        activePasteYAMLController = nil
        if let context = activeContext {
            context.uncommittedControlErrors.removeAll()
            context.findingNavigator.clear()
            context.previewController.scheduleBoardCanvasSync(for: context.session)
            announce("Replaced board from pasted YAML")
        }
    }

    // MARK: - Control-Local Draft Errors & Selection Navigation

    /// Updates control-local uncommitted error state for `selection` and announces validation
    /// summary changes concisely to VoiceOver.
    public func setUncommittedControlError(_ message: String?, for selection: DashboardEditSelection) {
        guard let context = activeContext else { return }
        let trimmed = message?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let trimmed, !trimmed.isEmpty {
            context.uncommittedControlErrors[selection] = trimmed
        } else {
            context.uncommittedControlErrors.removeValue(forKey: selection)
        }
        announceValidationCountIfChanged(in: context)
    }

    /// Jumps selection to the first blocking local issue (or first server finding if no local issues).
    public func navigateToFirstIssue() {
        guard let context = activeContext else { return }
        if let firstLocal = context.blockingLocalIssues.first {
            if context.session.isSelectionValid(firstLocal.selection) {
                try? context.session.select(firstLocal.selection)
                context.activeTab = .board
                announceSelection(firstLocal.selection, in: context.session)
            }
            return
        }
        if context.findingNavigator.hasFindings {
            _ = context.findingNavigator.selectFinding(at: 0, in: context.session)
            context.activeTab = .board
        }
    }

    /// Selects an entity and announces the selection change concisely to VoiceOver.
    public func selectEntity(_ selection: DashboardEditSelection) {
        guard let context = activeContext, context.session.selection != selection else { return }
        if (try? context.session.select(selection)) != nil {
            announceSelection(selection, in: context.session)
        }
    }

    /// Cycles selection forward (`delta > 0`) or backward (`delta < 0`) across all editable entities.
    @discardableResult
    public func navigateSelection(delta: Int) -> DashboardEditSelection? {
        guard let context = activeContext else { return nil }
        let ordered = orderedSelections(in: context.session.draft)
        guard !ordered.isEmpty else { return nil }
        let currentIndex = ordered.firstIndex(of: context.session.selection) ?? 0
        let nextIndex = (currentIndex + delta + ordered.count) % ordered.count
        let target = ordered[nextIndex]
        if (try? context.session.select(target)) != nil {
            announceSelection(target, in: context.session)
            return target
        }
        return nil
    }
}
