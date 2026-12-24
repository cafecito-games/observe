// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardDropTargetEvaluator {
    internal static func collectWidgetTargets(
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

    internal static func collectRowTargets(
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

    internal static func collectSectionTargets(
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

    internal static func findRowLocation(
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

    internal static func findWidgetLocation(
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
