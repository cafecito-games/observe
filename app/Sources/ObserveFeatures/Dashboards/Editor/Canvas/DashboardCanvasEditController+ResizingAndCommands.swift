// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI

extension DashboardCanvasEditController {
    // MARK: - Divider Drag Preview, Haptics & Single-Commit Lifecycle

    /// Begins a live divider drag preview between `leftWidgetID` and `rightWidgetID` in `rowID`.
    /// Fails closed on stale IDs, unsupported neighbors, or unsafe legacy row geometry.
    @discardableResult
    public func beginDividerResize(
        rowID: UUID,
        dividerIndex: Int,
        leftWidgetID: UUID,
        rightWidgetID: UUID
    ) -> Bool {
        cancelActiveDrag()
        guard let row = session.row(id: rowID),
            dividerIndex >= 0,
            dividerIndex + 1 < row.widgets.count,
            row.widgets[dividerIndex].id == leftWidgetID,
            row.widgets[dividerIndex + 1].id == rightWidgetID,
            row.widgets[dividerIndex].isConfigurable,
            row.widgets[dividerIndex + 1].isConfigurable,
            case .valid(let startingWidths) = DashboardRowLayoutEngine.evaluateHealth(for: row)
        else {
            activeDividerResize = nil
            return false
        }

        haptics.prepareDividerDrag()
        dividerHapticTracker = DashboardDividerHapticTracker(initialDelta: 0)
        activeDividerResize = DashboardDividerResizePreview(
            rowID: rowID,
            dividerIndex: dividerIndex,
            leftWidgetID: leftWidgetID,
            rightWidgetID: rightWidgetID,
            startingWidths: startingWidths,
            currentDelta: 0,
            previewWidths: startingWidths
        )
        return true
    }

    /// Updates live divider preview state from a pointer translation without dirtying ``session``.
    @discardableResult
    public func updateDividerResize(
        translationX: CGFloat,
        columnWidth: CGFloat,
        columnSpacing: CGFloat,
        layoutDirection: LayoutDirection = .leftToRight
    ) -> DashboardDividerResizePreview? {
        let proposedDelta = DashboardRowLayoutEngine.proposedColumnDelta(
            translationX: translationX,
            columnWidth: columnWidth,
            columnSpacing: columnSpacing,
            layoutDirection: layoutDirection
        )
        return updateDividerResize(proposedDelta: proposedDelta)
    }

    /// Updates live divider preview state from a proposed integer column delta.
    @discardableResult
    public func updateDividerResize(proposedDelta: Int) -> DashboardDividerResizePreview? {
        guard let current = activeDividerResize else { return nil }
        guard let row = session.row(id: current.rowID),
            current.dividerIndex + 1 < row.widgets.count,
            row.widgets[current.dividerIndex].id == current.leftWidgetID,
            row.widgets[current.dividerIndex + 1].id == current.rightWidgetID
        else {
            cancelDividerResize()
            return nil
        }

        let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: row)
        guard
            let transfer = try? DashboardRowLayoutEngine.transferDivider(
                widths: current.startingWidths,
                dividerIndex: current.dividerIndex,
                proposedDelta: proposedDelta,
                immutableIndices: immutable
            )
        else {
            return current
        }

        if dividerHapticTracker.recordAppliedDelta(transfer.appliedDelta) {
            haptics.emitColumnCrossed()
        }

        let updated = DashboardDividerResizePreview(
            rowID: current.rowID,
            dividerIndex: current.dividerIndex,
            leftWidgetID: current.leftWidgetID,
            rightWidgetID: current.rightWidgetID,
            startingWidths: current.startingWidths,
            currentDelta: transfer.appliedDelta,
            previewWidths: transfer.widths
        )
        activeDividerResize = updated
        return updated
    }

    /// Commits the active divider drag as a single atomic transaction on release. A zero-delta
    /// drag clears preview state as a pure no-op without materializing spans or dirtying the board.
    @discardableResult
    public func endDividerResize() -> Bool {
        guard let preview = activeDividerResize else { return false }
        activeDividerResize = nil
        dividerHapticTracker = DashboardDividerHapticTracker()

        guard preview.currentDelta != 0 else { return false }
        guard let row = session.row(id: preview.rowID),
            case .valid(let currentWidths) = DashboardRowLayoutEngine.evaluateHealth(for: row),
            currentWidths == preview.startingWidths
        else {
            return false
        }

        do {
            let transfer = try session.commitDividerResize(
                rowID: preview.rowID,
                leftWidgetID: preview.leftWidgetID,
                rightWidgetID: preview.rightWidgetID,
                proposedDelta: preview.currentDelta
            )
            if transfer.didChange, let updatedRow = session.row(id: preview.rowID) {
                announceDividerWidths(
                    row: updatedRow,
                    dividerIndex: preview.dividerIndex,
                    leftWidth: transfer.leftWidth,
                    rightWidth: transfer.rightWidth
                )
            }
            lastActionNotice = nil
            return transfer.didChange
        } catch {
            lastActionNotice = error.localizedDescription
            return false
        }
    }

    /// Cancels an active divider resize, restoring exact pre-drag widths with zero mutation.
    public func cancelDividerResize() {
        activeDividerResize = nil
        dividerHapticTracker = DashboardDividerHapticTracker()
    }

    /// Accessible discrete step for VoiceOver adjustable actions, contextual menus, and keyboard
    /// commands: transfers `deltaColumns` across `dividerIndex`, emits one light haptic if changed,
    /// commits atomically, and posts a width announcement.
    @discardableResult
    public func stepDivider(
        rowID: UUID,
        dividerIndex: Int,
        deltaColumns: Int
    ) -> String? {
        guard let row = session.row(id: rowID),
            dividerIndex >= 0,
            dividerIndex + 1 < row.widgets.count
        else {
            return nil
        }
        let leftWidget = row.widgets[dividerIndex]
        let rightWidget = row.widgets[dividerIndex + 1]

        do {
            let transfer = try session.commitDividerResize(
                rowID: rowID,
                leftWidgetID: leftWidget.id,
                rightWidgetID: rightWidget.id,
                proposedDelta: deltaColumns
            )
            let announcement = DashboardRowLayoutEngine.dividerAnnouncement(
                leftTitle: DashboardWidgetPaletteCatalog.displayTitle(for: leftWidget),
                leftColumns: transfer.leftWidth,
                rightTitle: DashboardWidgetPaletteCatalog.displayTitle(for: rightWidget),
                rightColumns: transfer.rightWidth
            )
            if transfer.didChange {
                haptics.emitColumnCrossed()
                announce(announcement)
            }
            lastActionNotice = nil
            return announcement
        } catch {
            lastActionNotice = error.localizedDescription
            return nil
        }
    }

    // MARK: - Structural Actions & Hardware Keyboard Commands

    public func setRowHeight(rowID: UUID, height: DashboardRowHeight) {
        do {
            let previous = session.row(id: rowID)?.height
            try session.setRowHeight(rowID: rowID, height: height)
            if previous != height {
                announce("Row height \(height.rawValue)")
            }
            lastActionNotice = nil
        } catch {
            lastActionNotice = error.localizedDescription
        }
    }

    @discardableResult
    public func duplicateWidget(id widgetID: UUID) -> UUID? {
        do {
            let copyID = try session.duplicateWidgetWithAllocation(id: widgetID)
            announce("Duplicated widget")
            lastActionNotice = nil
            return copyID
        } catch {
            lastActionNotice = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    public func deleteWidget(id widgetID: UUID) -> Bool {
        let availability = session.deleteWidgetAvailability(id: widgetID)
        guard availability.isEnabled else {
            lastActionNotice = availability.disabledReason
            return false
        }
        do {
            try session.removeWidgetWithRedistribution(id: widgetID)
            announce("Deleted widget")
            lastActionNotice = nil
            return true
        } catch {
            lastActionNotice = error.localizedDescription
            return false
        }
    }

    @discardableResult
    public func deleteRow(id rowID: UUID) -> Bool {
        let availability = session.deleteRowAvailability(id: rowID)
        guard availability.isEnabled else {
            lastActionNotice = availability.disabledReason
            return false
        }
        do {
            try session.removeRowWithSelectionFallback(rowID: rowID)
            announce("Deleted row")
            lastActionNotice = nil
            return true
        } catch {
            lastActionNotice = error.localizedDescription
            return false
        }
    }

    @discardableResult
    public func deleteSection(id sectionID: UUID) -> Bool {
        let availability = session.deleteSectionAvailability(id: sectionID)
        guard availability.isEnabled else {
            lastActionNotice = availability.disabledReason
            return false
        }
        do {
            try session.removeSectionWithSelectionFallback(sectionID: sectionID)
            authoringCollapsedSectionIDs.remove(sectionID)
            announce("Deleted section")
            lastActionNotice = nil
            return true
        } catch {
            lastActionNotice = error.localizedDescription
            return false
        }
    }

    /// Dispatches a hardware keyboard command against the current ``DashboardEditSession/selection``.
    @discardableResult
    public func handleKeyboardCommand(_ command: DashboardCanvasKeyboardCommand) -> Bool {
        switch command {
        case .shrinkLeadingOrSelectedWidget:
            return resizeSelectedWidget(delta: -1)
        case .widenLeadingOrSelectedWidget:
            return resizeSelectedWidget(delta: 1)
        case .moveSelectedWidgetBefore:
            return moveSelectedWidget(delta: -1)
        case .moveSelectedWidgetAfter:
            return moveSelectedWidget(delta: 1)
        case .moveSelectedWidgetToNewRow:
            return moveSelectedWidgetToNewRow()
        case .duplicateSelectedWidget:
            guard case .widget(let widgetID) = session.selection else { return false }
            return duplicateWidget(id: widgetID) != nil
        case .deleteSelectedEntity:
            return deleteSelectedEntity()
        case .setSelectedRowHeight(let height):
            return setSelectedRowHeight(height)
        }
    }

    // MARK: - Private Helpers

    private func moveSelectedWidget(delta: Int) -> Bool {
        guard case .widget(let widgetID) = session.selection else { return false }
        let moved = (try? session.stepWidgetPositionInRow(id: widgetID, delta: delta)) ?? false
        if moved {
            announce(delta < 0 ? "Moved widget earlier in row" : "Moved widget later in row")
        }
        return moved
    }

    private func moveSelectedWidgetToNewRow() -> Bool {
        guard case .widget(let widgetID) = session.selection else { return false }
        let moved = (try? session.moveWidgetToNewRowBelow(id: widgetID)) ?? false
        if moved { announce("Moved widget to new row") }
        return moved
    }

    private func setSelectedRowHeight(_ height: DashboardRowHeight) -> Bool {
        guard let rowID = activeRowIDForSelection() else { return false }
        setRowHeight(rowID: rowID, height: height)
        return true
    }

    private func resizeSelectedWidget(delta: Int) -> Bool {
        guard case .widget(let widgetID) = session.selection,
            let loc = session.location(forWidgetID: widgetID),
            let row = session.row(id: loc.rowID),
            row.widgets.count > 1
        else {
            return false
        }
        if loc.widgetIndex + 1 < row.widgets.count {
            return stepDivider(rowID: loc.rowID, dividerIndex: loc.widgetIndex, deltaColumns: delta) != nil
        }
        return stepDivider(rowID: loc.rowID, dividerIndex: loc.widgetIndex - 1, deltaColumns: -delta) != nil
    }

    private func deleteSelectedEntity() -> Bool {
        switch session.selection {
        case .widget(let widgetID):
            return deleteWidget(id: widgetID)
        case .row(let rowID):
            return deleteRow(id: rowID)
        case .section(let sectionID):
            return deleteSection(id: sectionID)
        case .board, .variable, .namedQuery, .namedFormula:
            return false
        }
    }

    private func activeRowIDForSelection() -> UUID? {
        switch session.selection {
        case .row(let rowID):
            return rowID
        case .widget(let widgetID):
            return session.location(forWidgetID: widgetID)?.rowID
        case .section(let sectionID):
            return session.section(id: sectionID)?.rows.first?.id
        case .board, .variable, .namedQuery, .namedFormula:
            return nil
        }
    }

    private func announceDividerWidths(
        row: DashboardRowDraft,
        dividerIndex: Int,
        leftWidth: Int,
        rightWidth: Int
    ) {
        guard dividerIndex >= 0, dividerIndex + 1 < row.widgets.count else { return }
        let message = DashboardRowLayoutEngine.dividerAnnouncement(
            leftTitle: DashboardWidgetPaletteCatalog.displayTitle(for: row.widgets[dividerIndex]),
            leftColumns: leftWidth,
            rightTitle: DashboardWidgetPaletteCatalog.displayTitle(for: row.widgets[dividerIndex + 1]),
            rightColumns: rightWidth
        )
        announce(message)
    }
}
