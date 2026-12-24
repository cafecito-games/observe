// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import Observation
import ObserveKit
import SwiftUI

/// Transient live preview state held during an active divider drag gesture.
///
/// Mutating this preview never modifies ``DashboardEditSession/draft``, never materializes
/// omitted wire spans, and never changes ``DashboardEditSession/isDirty`` until a single atomic
/// commit on release.
public struct DashboardDividerResizePreview: Sendable, Hashable {
    public let rowID: UUID
    public let dividerIndex: Int
    public let leftWidgetID: UUID
    public let rightWidgetID: UUID
    public let startingWidths: [Int]
    public let currentDelta: Int
    public let previewWidths: [Int]

    public var leftWidth: Int { previewWidths[dividerIndex] }
    public var rightWidth: Int { previewWidths[dividerIndex + 1] }

    public init(
        rowID: UUID,
        dividerIndex: Int,
        leftWidgetID: UUID,
        rightWidgetID: UUID,
        startingWidths: [Int],
        currentDelta: Int,
        previewWidths: [Int]
    ) {
        self.rowID = rowID
        self.dividerIndex = dividerIndex
        self.leftWidgetID = leftWidgetID
        self.rightWidgetID = rightWidgetID
        self.startingWidths = startingWidths
        self.currentDelta = currentDelta
        self.previewWidths = previewWidths
    }
}

/// Hardware keyboard commands providing drag-free parity for canvas resizing, reordering,
/// duplication, deletion, and row-height changes.
public enum DashboardCanvasKeyboardCommand: Sendable, Hashable {
    case shrinkLeadingOrSelectedWidget
    case widenLeadingOrSelectedWidget
    case moveSelectedWidgetBefore
    case moveSelectedWidgetAfter
    case moveSelectedWidgetToNewRow
    case duplicateSelectedWidget
    case deleteSelectedEntity
    case setSelectedRowHeight(DashboardRowHeight)
}

/// `@MainActor @Observable` controller coordinating transient edit-mode canvas gestures (drag/drop,
/// divider live preview, haptics, authoring collapse visibility, auto-scroll, keyboard commands,
/// and VoiceOver announcements) over the single ``DashboardEditSession`` source of truth.
@MainActor
@Observable
public final class DashboardCanvasEditController {
    public let session: DashboardEditSession
    internal let haptics: any DashboardEditHapticFeedback
    internal let announcer: any DashboardAccessibilityAnnouncing

    /// Ephemeral active drag payload while a palette, widget, row, or section drag is in flight.
    public internal(set) var activeDragPayload: DashboardEditDragPayload?
    /// Currently hovered valid line drop target during a drag gesture.
    public internal(set) var hoveredDropTarget: DashboardDropTarget?
    /// Active divider resize preview (nil when idle); never dirties the session while active.
    public internal(set) var activeDividerResize: DashboardDividerResizePreview?
    /// Authoring-only collapsed section IDs (distinct from each section's persisted `collapsed` flag).
    public internal(set) var authoringCollapsedSectionIDs: Set<UUID> = []
    /// Most recent auto-scroll edge directive computed during a drag gesture.
    public internal(set) var activeAutoScroll: DashboardDragAutoScrollDirection = .none
    /// Most recent VoiceOver announcement string emitted by a divider or structural action.
    public internal(set) var lastAccessibilityAnnouncement: String?
    /// Most recent non-fatal user-facing feedback message (for example, why a delete is disabled).
    public internal(set) var lastActionNotice: String?

    internal var dividerHapticTracker = DashboardDividerHapticTracker()

    public init(
        session: DashboardEditSession,
        haptics: (any DashboardEditHapticFeedback)? = nil,
        announcer: (any DashboardAccessibilityAnnouncing)? = nil
    ) {
        self.session = session
        self.haptics = haptics ?? SystemDashboardEditHaptics.makeDefault()
        self.announcer = announcer ?? SystemDashboardAccessibilityAnnouncer.makeDefault()
    }

    // MARK: - Effective Display Widths (Preview-Aware)

    /// Returns the effective 12-column widths to display for `rowID`, overlaying live divider drag
    /// preview widths without mutating the underlying session draft.
    public func displayWidths(forRowID rowID: UUID) -> [Int]? {
        if let preview = activeDividerResize, preview.rowID == rowID {
            return preview.previewWidths
        }
        return session.rowGeometryHealth(forRowID: rowID).effectiveWidths
    }

    // MARK: - Authoring Collapse Visibility (Distinct from Stored `collapsed`)

    /// Returns `true` when `sectionID` is collapsed in the authoring canvas UI.
    public func isAuthoringCollapsed(_ sectionID: UUID) -> Bool {
        authoringCollapsedSectionIDs.contains(sectionID)
    }

    /// Toggles authoring-only collapse visibility for `sectionID` without mutating the document's
    /// persisted `collapsed` wire field or `session.isDirty`.
    public func toggleAuthoringCollapse(sectionID: UUID) {
        if authoringCollapsedSectionIDs.contains(sectionID) {
            authoringCollapsedSectionIDs.remove(sectionID)
        } else {
            authoringCollapsedSectionIDs.insert(sectionID)
        }
    }

    /// Explicitly updates a section's stored `collapsed` wire default.
    public func setSectionStoredCollapsed(sectionID: UUID, collapsed: Bool) {
        do {
            try session.updateSection(id: sectionID, collapsed: collapsed)
            lastActionNotice = nil
        } catch {
            lastActionNotice = error.localizedDescription
        }
    }

    // MARK: - Scene Phase & Gesture Interruption Safety

    /// Cancels any in-flight drag or divider preview immediately when the app leaves the active
    /// foreground scene, restoring the exact pre-gesture session representation without mutation.
    public func handleScenePhaseChange(_ phase: ScenePhase) {
        guard phase != .active else { return }
        cancelActiveDrag()
        cancelDividerResize()
    }

    // MARK: - Drag & Line-Only Drop Lifecycle

    /// Begins tracking an edit-mode drag for `payload`, rejecting stale ephemeral IDs immediately.
    @discardableResult
    public func beginDrag(_ payload: DashboardEditDragPayload) -> Bool {
        cancelDividerResize()
        guard isPayloadValid(payload) else {
            cancelActiveDrag()
            return false
        }
        activeDragPayload = payload
        hoveredDropTarget = nil
        activeAutoScroll = .none
        return true
    }

    /// Returns the exact set of valid line targets for the active drag payload (empty when idle).
    public var validDropTargets: Set<DashboardDropTarget> {
        guard let payload = activeDragPayload else { return [] }
        return DashboardDropTargetEvaluator.validTargets(
            for: payload,
            in: session.draft,
            authoringCollapsedSectionIDs: authoringCollapsedSectionIDs
        )
    }

    /// Returns `true` when `target` should be displayed and enabled for the active drag payload.
    public func isDropTargetVisible(_ target: DashboardDropTarget) -> Bool {
        guard let payload = activeDragPayload else { return false }
        return DashboardDropTargetEvaluator.canAccept(
            target,
            payload: payload,
            in: session.draft,
            authoringCollapsedSectionIDs: authoringCollapsedSectionIDs
        )
    }

    /// Updates hovered target highlight, suppressing any target that became invalid mid-drag.
    public func setHoveredDropTarget(_ target: DashboardDropTarget?) {
        guard let target, let payload = activeDragPayload else {
            hoveredDropTarget = nil
            return
        }
        let valid = DashboardDropTargetEvaluator.canAccept(
            target,
            payload: payload,
            in: session.draft,
            authoringCollapsedSectionIDs: authoringCollapsedSectionIDs
        )
        hoveredDropTarget = valid ? target : nil
    }

    /// Updates spring-loaded auto-scroll edge state during an active drag gesture.
    @discardableResult
    public func updateDragAutoScroll(
        pointerY: CGFloat,
        viewportHeight: CGFloat,
        edgeThreshold: CGFloat = DashboardDragAutoScrollCalculator.defaultEdgeThreshold
    ) -> DashboardDragAutoScrollDirection {
        guard activeDragPayload != nil else {
            activeAutoScroll = .none
            return .none
        }
        let direction = DashboardDragAutoScrollCalculator.evaluate(
            pointerY: pointerY,
            viewportHeight: viewportHeight,
            edgeThreshold: edgeThreshold
        )
        activeAutoScroll = direction
        return direction
    }

    /// Stops edge auto-scroll when the drag leaves the scroll container without cancelling the drag.
    public func stopAutoScroll() {
        activeAutoScroll = .none
    }

    /// Handles a drag released over the canvas/palette background outside any valid line drop
    /// target by clearing active drag state with zero mutation to ``session``.
    public func handleBackgroundDropCancellation() {
        cancelActiveDrag()
    }

    /// Cancels the active drag gesture with zero mutation to ``session``.
    public func cancelActiveDrag() {
        activeDragPayload = nil
        hoveredDropTarget = nil
        activeAutoScroll = .none
    }

    /// Executes a drop of `payload` onto `target` atomically, re-validating fail-closed before
    /// committing. Stale IDs or invalid targets cancel cleanly with zero document mutation.
    @discardableResult
    public func performDrop(
        payload: DashboardEditDragPayload,
        onto target: DashboardDropTarget
    ) -> Bool {
        defer { cancelActiveDrag() }
        guard
            DashboardDropTargetEvaluator.canAccept(
                target,
                payload: payload,
                in: session.draft,
                authoringCollapsedSectionIDs: authoringCollapsedSectionIDs
            )
        else {
            return false
        }

        do {
            switch payload {
            case .paletteWidget(let widgetType):
                _ = try session.dropPaletteWidget(widgetType, onto: target)
                announce("Added \(DashboardWidgetPaletteCatalog.item(for: widgetType).title)")
            case .widget(let widgetID):
                try session.moveWidgetAtomically(id: widgetID, onto: target)
                announce("Moved widget")
            case .row(let rowID):
                try session.moveRowAtomically(rowID: rowID, onto: target)
                announce("Moved row")
            case .section(let sectionID):
                try session.moveSectionAtomically(sectionID: sectionID, onto: target)
                announce("Moved section")
            }
            lastActionNotice = nil
            return true
        } catch {
            lastActionNotice = error.localizedDescription
            return false
        }
    }

    /// Adds a palette widget using deterministic tap-to-add placement, expanding an authoring-
    /// collapsed destination section if needed.
    @discardableResult
    public func tapAddPaletteWidget(_ widgetType: DashboardWidgetType) -> UUID? {
        do {
            let widgetID = try session.tapAddPaletteWidget(widgetType)
            if let loc = session.location(forWidgetID: widgetID) {
                authoringCollapsedSectionIDs.remove(loc.sectionID)
            }
            announce("Added \(DashboardWidgetPaletteCatalog.item(for: widgetType).title)")
            lastActionNotice = nil
            return widgetID
        } catch {
            lastActionNotice = error.localizedDescription
            return nil
        }
    }

    internal func announce(_ message: String) {
        lastAccessibilityAnnouncement = message
        announcer.announce(message)
    }

    private func isPayloadValid(_ payload: DashboardEditDragPayload) -> Bool {
        switch payload {
        case .paletteWidget(let widgetType):
            return !session.draft.sections.isEmpty
                && session.addPaletteWidgetAvailability(widgetType).isEnabled
        case .widget(let widgetID):
            return session.location(forWidgetID: widgetID) != nil
        case .row(let rowID):
            return session.location(forRowID: rowID) != nil
        case .section(let sectionID):
            return session.section(id: sectionID) != nil
        }
    }
}
