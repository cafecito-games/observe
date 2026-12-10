// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    /// Inserts a widget draft into `rowID` at `index` (or appends when `index == nil`), failing
    /// closed if the row would violate 12-column span invariants.
    @discardableResult
    public func insertWidget(
        _ widget: DashboardWidgetDraft,
        intoRow rowID: UUID,
        at index: Int? = nil
    ) throws -> UUID {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }
        try ensureWidgetIDIsUnused(widget)

        var candidate = draft
        let existingCount =
            candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex].widgets.count
        let insertionIndex = index ?? existingCount
        guard (0...existingCount).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: rowEntity(for: rowLocation),
                reason: "insertion index \(insertionIndex) is out of bounds."
            )
        }

        candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex].widgets.insert(
            widget,
            at: insertionIndex
        )
        _ = try candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
            .resolveEffectiveSpans(
                sectionID: rowLocation.sectionKey,
                rowIndex: rowLocation.rowIndex
            )
        try commitCandidate(candidate)
        return widget.id
    }

    /// Moves a known or unsupported widget within its row, across rows, or across sections while
    /// keeping its ephemeral UUID and raw JSON object completely intact.
    public func moveWidget(
        id widgetID: UUID,
        toRow destinationRowID: UUID,
        at destinationIndex: Int,
        pruneEmptySourceContainers: Bool = true
    ) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        guard let destination = location(forRowID: destinationRowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: destinationRowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }

        if source.rowID == destination.rowID {
            try reorderWidgetWithinRow(source: source, destinationIndex: destinationIndex)
            return
        }
        try moveWidgetAcrossRows(
            source: source,
            destination: destination,
            destinationIndex: destinationIndex,
            pruneEmptySourceContainers: pruneEmptySourceContainers
        )
    }

    /// Duplicates a known or unsupported widget with a fresh ephemeral UUID and identical raw JSON
    /// object into `destinationRowID` (defaulting to the source row immediately after the original).
    @discardableResult
    public func duplicateWidget(
        id widgetID: UUID,
        intoRow destinationRowID: UUID? = nil,
        at destinationIndex: Int? = nil
    ) throws -> UUID {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let original =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
        let copy = original.duplicateWithFreshIdentity()
        let targetRowID = destinationRowID ?? source.rowID
        let targetIndex =
            destinationIndex ?? (targetRowID == source.rowID ? source.widgetIndex + 1 : nil)
        return try insertWidget(copy, intoRow: targetRowID, at: targetIndex)
    }

    /// Duplicates a known or unsupported widget into a new row immediately below its current row,
    /// preserving the widget's raw JSON object verbatim even when the source row is full.
    @discardableResult
    public func duplicateWidgetIntoNewRow(
        id widgetID: UUID,
        height: DashboardRowHeight = .medium
    ) throws -> (rowID: UUID, widgetID: UUID) {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let original =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
        let copy = original.duplicateWithFreshIdentity()
        let rowID = try addRow(
            inSection: source.sectionID,
            height: height,
            widget: copy,
            at: source.rowIndex + 1
        )
        return (rowID: rowID, widgetID: copy.id)
    }

    /// Transactionally mutates a recognized version-1 widget by ephemeral UUID.
    ///
    /// Fails closed with ``DashboardEditError/unsupportedWidgetNotConfigurable(widgetID:rawType:)``
    /// for unsupported future widgets, preserves all untouched unknown keys verbatim, and validates
    /// 12-column row invariants when `span` changes.
    public func updateWidget(
        id widgetID: UUID,
        _ mutate: (inout DashboardKnownWidgetMutation) throws -> Void
    ) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let existing =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
        guard existing.isConfigurable else {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: existing.id,
                rawType: existing.rawType
            )
        }

        var mutation = DashboardKnownWidgetMutation(draft: existing)
        try mutate(&mutation)
        guard mutation.draft != existing else { return }

        var candidate = draft
        candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex] =
            mutation.draft
        if mutation.didChangeSpan {
            _ = try candidate.sections[source.sectionIndex].rows[source.rowIndex]
                .resolveEffectiveSpans(
                    sectionID: source.sectionKey,
                    rowIndex: source.rowIndex
                )
        }
        try commitCandidate(candidate)
    }

    /// Removes a known or unsupported widget by ephemeral UUID.
    public func removeWidget(id widgetID: UUID, pruneEmptyContainers: Bool = true) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let widget =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
        guard draft.widgetCount > 1 else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                reason: "cannot remove the last widget on the dashboard."
            )
        }

        let rowWouldBeEmpty =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count == 1
        if rowWouldBeEmpty, !pruneEmptyContainers {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .row(
                    id: source.rowID,
                    sectionID: source.sectionKey,
                    rowIndex: source.rowIndex,
                    field: "widgets"
                ),
                reason: "removing the only widget in this row would leave an empty row."
            )
        }

        let nextSelection = resolveSelectionAfterWidgetRemoval(
            source: source,
            rowWouldBeEmpty: rowWouldBeEmpty
        )
        var candidate = draft
        if rowWouldBeEmpty {
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            if candidate.sections[source.sectionIndex].rows.isEmpty {
                candidate.sections.remove(at: source.sectionIndex)
            }
        } else {
            candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.remove(
                at: source.widgetIndex
            )
        }
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    // MARK: - Private Helpers

    private func reorderWidgetWithinRow(
        source: DashboardWidgetDraftLocation,
        destinationIndex: Int
    ) throws {
        let widgetCount = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count
        guard (0..<widgetCount).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: source.widgetID, rawType: "widget", field: nil),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        guard source.widgetIndex != destinationIndex else { return }

        var candidate = draft
        let moved = candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.remove(
            at: source.widgetIndex
        )
        candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.insert(
            moved,
            at: destinationIndex
        )
        try commitCandidate(candidate)
    }

    private func moveWidgetAcrossRows(
        source: DashboardWidgetDraftLocation,
        destination: DashboardRowDraftLocation,
        destinationIndex: Int,
        pruneEmptySourceContainers: Bool
    ) throws {
        let destinationCount =
            draft.sections[destination.sectionIndex].rows[destination.rowIndex].widgets.count
        guard (0...destinationCount).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: rowEntity(for: destination),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        let sourceRowWouldBeEmpty =
            draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count == 1
        if sourceRowWouldBeEmpty, !pruneEmptySourceContainers {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .row(
                    id: source.rowID,
                    sectionID: source.sectionKey,
                    rowIndex: source.rowIndex,
                    field: "widgets"
                ),
                reason: "moving the only widget out of its row would leave the row empty."
            )
        }

        var candidate = draft
        let movedWidget = candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets
            .remove(at: source.widgetIndex)
        candidate.sections[destination.sectionIndex].rows[destination.rowIndex].widgets.insert(
            movedWidget,
            at: destinationIndex
        )
        _ = try candidate.sections[destination.sectionIndex].rows[destination.rowIndex]
            .resolveEffectiveSpans(
                sectionID: destination.sectionKey,
                rowIndex: destination.rowIndex
            )
        if sourceRowWouldBeEmpty {
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            if candidate.sections[source.sectionIndex].rows.isEmpty {
                candidate.sections.remove(at: source.sectionIndex)
            }
        }
        try commitCandidate(candidate)
    }

    private func resolveSelectionAfterWidgetRemoval(
        source: DashboardWidgetDraftLocation,
        rowWouldBeEmpty: Bool
    ) -> DashboardEditSelection {
        let sectionWouldBeEmpty =
            rowWouldBeEmpty && draft.sections[source.sectionIndex].rows.count == 1
        let affected =
            selection == .widget(source.widgetID)
            || (rowWouldBeEmpty && selection == .row(source.rowID))
            || (sectionWouldBeEmpty && selection == .section(source.sectionID))
        guard affected else {
            return selection
        }
        let rowWidgets = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets
        if rowWidgets.count > 1 {
            let neighborIndex = source.widgetIndex > 0 ? source.widgetIndex - 1 : 1
            return .widget(rowWidgets[neighborIndex].id)
        }
        let sectionRows = draft.sections[source.sectionIndex].rows
        if sectionRows.count > 1 {
            let neighborRowIndex = source.rowIndex > 0 ? source.rowIndex - 1 : 1
            if let neighborWidget = sectionRows[neighborRowIndex].widgets.first {
                return .widget(neighborWidget.id)
            }
        }
        return .board
    }
}
