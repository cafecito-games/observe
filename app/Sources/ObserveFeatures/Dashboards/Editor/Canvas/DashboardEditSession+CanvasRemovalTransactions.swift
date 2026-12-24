// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    /// Duplicates `widgetID` (known or unsupported) with a fresh ephemeral UUID and exact raw-field
    /// copy, inserting immediately after it using 12-column donor allocation when capacity exists, or
    /// creating a new medium row immediately below when valid.
    @discardableResult
    public func duplicateWidgetWithAllocation(id widgetID: UUID) throws -> UUID {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let availability = duplicateWidgetAvailability(id: widgetID)
        guard availability.isEnabled else {
            let widget =
                draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
            throw DashboardEditError.structuralInvariantViolation(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                reason: availability.disabledReason ?? "Widget cannot be duplicated."
            )
        }
        var sourceRow = draft.sections[source.sectionIndex].rows[source.rowIndex]
        var copy = sourceRow.widgets[source.widgetIndex].duplicateWithFreshIdentity()
        try ensureWidgetIDIsUnused(copy)

        let requiredColumns =
            copy.isUnsupported
            ? (copy.span ?? DashboardRowLayoutEngine.minimumWidgetSpan)
            : DashboardRowLayoutEngine.minimumWidgetSpan
        let canInsertInRow = DashboardDropTargetEvaluator.rowCanAcceptInsertion(
            sourceRow,
            requiredColumns: requiredColumns,
            isUnsupportedOmittedSpan: copy.isUnsupported && copy.span == nil
        )
        let startingWidths = DashboardRowLayoutEngine.evaluateHealth(for: sourceRow).effectiveWidths

        if let startingWidths, canInsertInRow {
            let priorWidth = startingWidths[source.widgetIndex]
            let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: sourceRow)
            let allocation = try DashboardRowLayoutEngine.allocateInsertion(
                into: startingWidths,
                at: source.widgetIndex + 1,
                requestedColumns: copy.isUnsupported ? (copy.span ?? priorWidth) : priorWidth,
                minimumRequiredColumns: requiredColumns,
                immutableIndices: immutable
            )
            sourceRow.widgets.insert(copy, at: source.widgetIndex + 1)
            Self.materializeExplicitSpans(allocation.widths, into: &sourceRow)

            var candidate = draft
            candidate.sections[source.sectionIndex].rows[source.rowIndex] = sourceRow
            try commitCandidate(candidate, preferredSelection: .widget(copy.id))
            return copy.id
        }

        return try commitDuplicateInNewRow(copy, after: source)
    }

    private func commitDuplicateInNewRow(
        _ initialCopy: DashboardWidgetDraft,
        after source: DashboardWidgetDraftLocation
    ) throws -> UUID {
        var copy = initialCopy
        if copy.isConfigurable {
            copy.span = DashboardRowLayoutEngine.totalColumns
            copy.rawObject["span"] = .integer(Int64(DashboardRowLayoutEngine.totalColumns))
        }
        let newRow = DashboardRowDraft(
            height: DashboardRowLayoutEngine.defaultNewRowHeight,
            widgets: [copy]
        )
        var candidate = draft
        candidate.sections[source.sectionIndex].rows.insert(newRow, at: source.rowIndex + 1)
        try commitCandidate(candidate, preferredSelection: .widget(copy.id))
        return copy.id
    }

    /// Removes `widgetID`, transferring its freed columns to the immediate left survivor (or
    /// immediate right survivor), removing the row/section when emptied, and selecting the nearest
    /// surviving sibling widget, row, or section.
    public func removeWidgetWithRedistribution(id widgetID: UUID) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let availability = deleteWidgetAvailability(id: widgetID)
        guard availability.isEnabled else {
            let widget =
                draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
            throw DashboardEditError.structuralInvariantViolation(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                reason: availability.disabledReason ?? "cannot remove the last widget on the dashboard."
            )
        }

        let nextSelection = resolvePredictableSelectionAfterWidgetDeletion(source: source)
        var candidate = draft
        var sourceRow = candidate.sections[source.sectionIndex].rows[source.rowIndex]

        if sourceRow.widgets.count == 1 {
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            if candidate.sections[source.sectionIndex].rows.isEmpty {
                candidate.sections.remove(at: source.sectionIndex)
            }
        } else {
            try removeWidgetFromMultiWidgetRow(&sourceRow, at: source.widgetIndex)
            candidate.sections[source.sectionIndex].rows[source.rowIndex] = sourceRow
        }

        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    // MARK: - Internal Shared Row Helpers

    internal func requireHealthyRowWidths(
        _ row: DashboardRowDraft,
        location: DashboardRowDraftLocation
    ) throws -> [Int] {
        let health = DashboardRowLayoutEngine.evaluateHealth(for: row)
        guard case .valid(let widths) = health else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: location),
                reason: health.invalidReason ?? "Row geometry is not safely editable."
            )
        }
        return widths
    }

    internal func removeWidgetFromMultiWidgetRow(
        _ row: inout DashboardRowDraft,
        at widgetIndex: Int
    ) throws {
        let health = DashboardRowLayoutEngine.evaluateHealth(for: row)
        let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: row)
        row.widgets.remove(at: widgetIndex)
        guard case .valid(let startingWidths) = health else { return }
        let removal = try DashboardRowLayoutEngine.allocateRemoval(
            from: startingWidths,
            at: widgetIndex,
            immutableIndices: immutable
        )
        if case .redistributed(let updatedWidths, let recipientIndex) = removal, recipientIndex != nil {
            Self.materializeExplicitSpans(updatedWidths, into: &row)
        }
    }

    internal func removeWidgetFromMultiWidgetRowStrict(
        _ row: inout DashboardRowDraft,
        at widgetIndex: Int,
        source: DashboardWidgetDraftLocation
    ) throws {
        let rowLocation = DashboardRowDraftLocation(
            sectionID: source.sectionID,
            sectionKey: source.sectionKey,
            sectionIndex: source.sectionIndex,
            rowID: source.rowID,
            rowIndex: source.rowIndex
        )
        let startingWidths = try requireHealthyRowWidths(row, location: rowLocation)
        let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: row)
        let removal = try DashboardRowLayoutEngine.allocateRemoval(
            from: startingWidths,
            at: widgetIndex,
            immutableIndices: immutable
        )
        row.widgets.remove(at: widgetIndex)
        if case .redistributed(let updatedWidths, let recipientIndex) = removal, recipientIndex != nil {
            Self.materializeExplicitSpans(updatedWidths, into: &row)
        }
    }

    internal func fallbackSelectionOutsideRow(
        sectionIndex: Int,
        rowIndex: Int
    ) -> DashboardEditSelection {
        let sectionRows = draft.sections[sectionIndex].rows
        if sectionRows.count > 1 {
            let siblingRowIndex = rowIndex > 0 ? rowIndex - 1 : 1
            if let neighborWidget = sectionRows[siblingRowIndex].widgets.first {
                return .widget(neighborWidget.id)
            }
            return .row(sectionRows[siblingRowIndex].id)
        }
        if draft.sections.count > 1 {
            let siblingSectionIndex = sectionIndex > 0 ? sectionIndex - 1 : 1
            let siblingSection = draft.sections[siblingSectionIndex]
            if let neighborWidget = siblingSection.rows.first?.widgets.first {
                return .widget(neighborWidget.id)
            }
            return .section(siblingSection.id)
        }
        return .board
    }

    private func resolvePredictableSelectionAfterWidgetDeletion(
        source: DashboardWidgetDraftLocation
    ) -> DashboardEditSelection {
        let rowWillBeEmpty = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count == 1
        let sectionWillBeEmpty = rowWillBeEmpty && draft.sections[source.sectionIndex].rows.count == 1
        let affected =
            selection == .widget(source.widgetID)
            || (rowWillBeEmpty && selection == .row(source.rowID))
            || (sectionWillBeEmpty && selection == .section(source.sectionID))
        guard affected else { return selection }

        let rowWidgets = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets
        if rowWidgets.count > 1 {
            let siblingIndex = source.widgetIndex > 0 ? source.widgetIndex - 1 : 1
            return .widget(rowWidgets[siblingIndex].id)
        }
        return fallbackSelectionOutsideRow(sectionIndex: source.sectionIndex, rowIndex: source.rowIndex)
    }
}
