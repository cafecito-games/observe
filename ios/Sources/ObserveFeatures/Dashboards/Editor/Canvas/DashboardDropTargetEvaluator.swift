// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure fail-closed evaluator deciding which line targets are valid and visible for an active drag
/// payload so that no disabled or failing drop target is ever shown.
public enum DashboardDropTargetEvaluator: Sendable {
    /// Returns `true` if `target` can accept `payload` atomically without violating 12-column or
    /// non-empty structural invariants.
    public static func canAccept(
        _ target: DashboardDropTarget,
        payload: DashboardEditDragPayload,
        in draft: DashboardDocumentDraft,
        authoringCollapsedSectionIDs: Set<UUID> = []
    ) -> Bool {
        switch payload {
        case .paletteWidget:
            return canAcceptPaletteWidget(
                at: target,
                in: draft,
                collapsedSectionIDs: authoringCollapsedSectionIDs
            )
        case .widget(let widgetID):
            return canAcceptExistingWidget(
                widgetID: widgetID,
                at: target,
                in: draft,
                collapsedSectionIDs: authoringCollapsedSectionIDs
            )
        case .row(let rowID):
            return canAcceptExistingRow(
                rowID: rowID,
                at: target,
                in: draft,
                collapsedSectionIDs: authoringCollapsedSectionIDs
            )
        case .section(let sectionID):
            return canAcceptExistingSection(sectionID: sectionID, at: target, in: draft)
        }
    }

    /// Computes the exact set of valid line targets to reveal on the canvas for `payload`.
    public static func validTargets(
        for payload: DashboardEditDragPayload,
        in draft: DashboardDocumentDraft,
        authoringCollapsedSectionIDs: Set<UUID> = []
    ) -> Set<DashboardDropTarget> {
        switch payload {
        case .paletteWidget, .widget:
            return collectWidgetTargets(
                for: payload,
                in: draft,
                collapsedSectionIDs: authoringCollapsedSectionIDs
            )
        case .row:
            return collectRowTargets(
                for: payload,
                in: draft,
                collapsedSectionIDs: authoringCollapsedSectionIDs
            )
        case .section:
            return collectSectionTargets(for: payload, in: draft)
        }
    }

    /// Returns `true` when `row` has healthy 12-column geometry and at least `requiredColumns`
    /// configurable donor columns available for insertion.
    public static func rowCanAcceptInsertion(
        _ row: DashboardRowDraft,
        requiredColumns: Int = DashboardRowLayoutEngine.minimumWidgetSpan,
        isUnsupportedOmittedSpan: Bool = false
    ) -> Bool {
        guard case .valid(let widths) = DashboardRowLayoutEngine.evaluateHealth(for: row) else {
            return false
        }
        let hasOmittedUnsupported = row.widgets.contains { $0.isUnsupported && $0.span == nil }
        if isUnsupportedOmittedSpan, hasOmittedUnsupported {
            return false
        }
        let immutableIndices = immutableWidgetIndices(in: row)
        return DashboardRowLayoutEngine.donorCapacity(
            for: widths,
            immutableIndices: immutableIndices
        ) >= max(DashboardRowLayoutEngine.minimumWidgetSpan, requiredColumns)
    }

    /// Indices of unsupported widgets in `row` whose raw `span` cannot be mutated.
    public static func immutableWidgetIndices(in row: DashboardRowDraft) -> Set<Int> {
        var indices: Set<Int> = []
        for (index, widget) in row.widgets.enumerated() where widget.isUnsupported {
            indices.insert(index)
        }
        return indices
    }
}

extension DashboardDropTargetEvaluator {
    private struct ExistingWidgetDragContext {
        let source: DashboardWidgetDraftLocation
        let sourceRow: DashboardRowDraft
        let draft: DashboardDocumentDraft
        let collapsedSectionIDs: Set<UUID>
    }

    private static func collectWidgetTargets(
        for payload: DashboardEditDragPayload,
        in draft: DashboardDocumentDraft,
        collapsedSectionIDs: Set<UUID>
    ) -> Set<DashboardDropTarget> {
        var targets: Set<DashboardDropTarget> = []
        for section in draft.sections where !collapsedSectionIDs.contains(section.id) {
            for rowIndex in 0...section.rows.count {
                let target = DashboardDropTarget.newRow(
                    sectionID: section.id,
                    rowInsertionIndex: rowIndex
                )
                if canAccept(
                    target,
                    payload: payload,
                    in: draft,
                    authoringCollapsedSectionIDs: collapsedSectionIDs
                ) {
                    targets.insert(target)
                }
            }
            for row in section.rows {
                for slotIndex in 0...row.widgets.count {
                    let target = DashboardDropTarget.inRowWidgetSlot(
                        sectionID: section.id,
                        rowID: row.id,
                        insertionIndex: slotIndex
                    )
                    if canAccept(
                        target,
                        payload: payload,
                        in: draft,
                        authoringCollapsedSectionIDs: collapsedSectionIDs
                    ) {
                        targets.insert(target)
                    }
                }
            }
        }
        return targets
    }

    private static func collectRowTargets(
        for payload: DashboardEditDragPayload,
        in draft: DashboardDocumentDraft,
        collapsedSectionIDs: Set<UUID>
    ) -> Set<DashboardDropTarget> {
        var targets: Set<DashboardDropTarget> = []
        for section in draft.sections where !collapsedSectionIDs.contains(section.id) {
            for rowIndex in 0...section.rows.count {
                let target = DashboardDropTarget.newRow(
                    sectionID: section.id,
                    rowInsertionIndex: rowIndex
                )
                if canAccept(
                    target,
                    payload: payload,
                    in: draft,
                    authoringCollapsedSectionIDs: collapsedSectionIDs
                ) {
                    targets.insert(target)
                }
            }
        }
        return targets
    }

    private static func collectSectionTargets(
        for payload: DashboardEditDragPayload,
        in draft: DashboardDocumentDraft
    ) -> Set<DashboardDropTarget> {
        var targets: Set<DashboardDropTarget> = []
        for index in 0...draft.sections.count {
            let target = DashboardDropTarget.sectionReorder(sectionInsertionIndex: index)
            if canAccept(target, payload: payload, in: draft) {
                targets.insert(target)
            }
        }
        return targets
    }

    private static func canAcceptPaletteWidget(
        at target: DashboardDropTarget,
        in draft: DashboardDocumentDraft,
        collapsedSectionIDs: Set<UUID>
    ) -> Bool {
        switch target {
        case .inRowWidgetSlot(let sectionID, let rowID, let insertionIndex):
            guard !collapsedSectionIDs.contains(sectionID),
                let rowLocation = findRowLocation(forRowID: rowID, in: draft),
                rowLocation.sectionID == sectionID
            else {
                return false
            }
            let row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
            return (0...row.widgets.count).contains(insertionIndex) && rowCanAcceptInsertion(row)

        case .newRow(let sectionID, let rowInsertionIndex):
            guard !collapsedSectionIDs.contains(sectionID),
                let section = draft.sections.first(where: { $0.id == sectionID })
            else {
                return false
            }
            return (0...section.rows.count).contains(rowInsertionIndex)

        case .sectionReorder:
            return false
        }
    }

    private static func canAcceptExistingWidget(
        widgetID: UUID,
        at target: DashboardDropTarget,
        in draft: DashboardDocumentDraft,
        collapsedSectionIDs: Set<UUID>
    ) -> Bool {
        guard let source = findWidgetLocation(forWidgetID: widgetID, in: draft) else {
            return false
        }
        let context = ExistingWidgetDragContext(
            source: source,
            sourceRow: draft.sections[source.sectionIndex].rows[source.rowIndex],
            draft: draft,
            collapsedSectionIDs: collapsedSectionIDs
        )
        switch target {
        case .inRowWidgetSlot(let sectionID, let rowID, let insertionIndex):
            return canDropWidgetInRow(
                context: context,
                sectionID: sectionID,
                rowID: rowID,
                insertionIndex: insertionIndex
            )
        case .newRow(let sectionID, let rowInsertionIndex):
            return canDropWidgetIntoNewRow(
                context: context,
                sectionID: sectionID,
                rowInsertionIndex: rowInsertionIndex
            )
        case .sectionReorder:
            return false
        }
    }

    private static func canDropWidgetInRow(
        context: ExistingWidgetDragContext,
        sectionID: UUID,
        rowID: UUID,
        insertionIndex: Int
    ) -> Bool {
        guard !context.collapsedSectionIDs.contains(sectionID),
            let destination = findRowLocation(forRowID: rowID, in: context.draft),
            destination.sectionID == sectionID
        else {
            return false
        }
        let destinationRow = context.draft.sections[destination.sectionIndex].rows[destination.rowIndex]
        guard (0...destinationRow.widgets.count).contains(insertionIndex) else {
            return false
        }
        if context.source.rowID == destination.rowID {
            return insertionIndex != context.source.widgetIndex
                && insertionIndex != context.source.widgetIndex + 1
        }
        let sourceHealthy =
            context.sourceRow.widgets.count == 1
            || DashboardRowLayoutEngine.evaluateHealth(for: context.sourceRow).isValid
        guard sourceHealthy else { return false }

        let draggedWidget = context.sourceRow.widgets[context.source.widgetIndex]
        let requiredColumns =
            draggedWidget.isUnsupported
            ? (draggedWidget.span ?? DashboardRowLayoutEngine.minimumWidgetSpan)
            : DashboardRowLayoutEngine.minimumWidgetSpan
        return rowCanAcceptInsertion(
            destinationRow,
            requiredColumns: requiredColumns,
            isUnsupportedOmittedSpan: draggedWidget.isUnsupported && draggedWidget.span == nil
        )
    }

    private static func canDropWidgetIntoNewRow(
        context: ExistingWidgetDragContext,
        sectionID: UUID,
        rowInsertionIndex: Int
    ) -> Bool {
        guard !context.collapsedSectionIDs.contains(sectionID),
            let section = context.draft.sections.first(where: { $0.id == sectionID }),
            (0...section.rows.count).contains(rowInsertionIndex)
        else {
            return false
        }
        let isNoOpSlot =
            context.sourceRow.widgets.count == 1
            && sectionID == context.source.sectionID
            && (rowInsertionIndex == context.source.rowIndex
                || rowInsertionIndex == context.source.rowIndex + 1)
        if isNoOpSlot {
            return false
        }
        return context.sourceRow.widgets.count == 1
            || DashboardRowLayoutEngine.evaluateHealth(for: context.sourceRow).isValid
    }

    private static func canAcceptExistingRow(
        rowID: UUID,
        at target: DashboardDropTarget,
        in draft: DashboardDocumentDraft,
        collapsedSectionIDs: Set<UUID>
    ) -> Bool {
        guard let source = findRowLocation(forRowID: rowID, in: draft),
            case .newRow(let sectionID, let rowInsertionIndex) = target,
            !collapsedSectionIDs.contains(sectionID),
            let section = draft.sections.first(where: { $0.id == sectionID }),
            (0...section.rows.count).contains(rowInsertionIndex)
        else {
            return false
        }
        let isSameNoOp =
            sectionID == source.sectionID
            && (rowInsertionIndex == source.rowIndex || rowInsertionIndex == source.rowIndex + 1)
        return !isSameNoOp
    }

    private static func canAcceptExistingSection(
        sectionID: UUID,
        at target: DashboardDropTarget,
        in draft: DashboardDocumentDraft
    ) -> Bool {
        guard let sourceIndex = draft.sections.firstIndex(where: { $0.id == sectionID }),
            case .sectionReorder(let insertionIndex) = target,
            (0...draft.sections.count).contains(insertionIndex)
        else {
            return false
        }
        return insertionIndex != sourceIndex && insertionIndex != sourceIndex + 1
    }

    private static func findRowLocation(
        forRowID rowID: UUID,
        in draft: DashboardDocumentDraft
    ) -> DashboardRowDraftLocation? {
        for (sIdx, section) in draft.sections.enumerated() {
            for (rIdx, row) in section.rows.enumerated() where row.id == rowID {
                return DashboardRowDraftLocation(
                    sectionID: section.id,
                    sectionKey: section.sectionID,
                    sectionIndex: sIdx,
                    rowID: row.id,
                    rowIndex: rIdx
                )
            }
        }
        return nil
    }

    private static func findWidgetLocation(
        forWidgetID widgetID: UUID,
        in draft: DashboardDocumentDraft
    ) -> DashboardWidgetDraftLocation? {
        for (sIdx, section) in draft.sections.enumerated() {
            for (rIdx, row) in section.rows.enumerated() {
                for (wIdx, widget) in row.widgets.enumerated() where widget.id == widgetID {
                    return DashboardWidgetDraftLocation(
                        sectionID: section.id,
                        sectionKey: section.sectionID,
                        sectionIndex: sIdx,
                        rowID: row.id,
                        rowIndex: rIdx,
                        widgetID: widget.id,
                        widgetIndex: wIdx
                    )
                }
            }
        }
        return nil
    }
}
