// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    // MARK: - Atomic Widget Move, Duplicate & Reorder

    /// Moves an existing widget (known or unsupported) onto a line drop target in one atomic
    /// transaction, rebalancing spans through ``DashboardRowLayoutEngine`` and selecting the widget.
    public func moveWidgetAtomically(
        id widgetID: UUID,
        onto target: DashboardDropTarget
    ) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        switch target {
        case .inRowWidgetSlot(let sectionID, let rowID, let insertionIndex):
            guard let destination = location(forRowID: rowID), destination.sectionID == sectionID else {
                throw DashboardEditError.entityNotFound(
                    entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
                )
            }
            if source.rowID == destination.rowID {
                try reorderWidgetPreservingSpans(source: source, insertionIndex: insertionIndex)
                return
            }
            try moveWidgetAcrossRowsWithAllocation(
                source: source,
                destination: destination,
                insertionIndex: insertionIndex
            )

        case .newRow(let sectionID, let rowInsertionIndex):
            try moveWidgetIntoNewRowAtomically(
                source: source,
                destinationSectionID: sectionID,
                rowInsertionIndex: rowInsertionIndex
            )

        case .sectionReorder:
            throw DashboardEditError.structuralInvariantViolation(
                entity: .board(field: "sections"),
                reason: "Cannot drop a widget onto a section reorder line."
            )
        }
    }

    /// Moves `widgetID` one slot earlier (`delta = -1`) or later (`delta = +1`) within its row,
    /// preserving spans verbatim.
    @discardableResult
    public func stepWidgetPositionInRow(id widgetID: UUID, delta: Int) throws -> Bool {
        guard delta != 0 else { return false }
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let count = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count
        let destinationIndex = source.widgetIndex + delta
        guard (0..<count).contains(destinationIndex), destinationIndex != source.widgetIndex else {
            return false
        }
        var candidate = draft
        let moved = candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.remove(
            at: source.widgetIndex
        )
        candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.insert(
            moved,
            at: destinationIndex
        )
        try commitCandidate(candidate, preferredSelection: .widget(widgetID))
        return true
    }

    /// Moves `widgetID` out of its current row into a newly created medium row immediately below.
    @discardableResult
    public func moveWidgetToNewRowBelow(id widgetID: UUID) throws -> Bool {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
            )
        }
        let sourceRow = draft.sections[source.sectionIndex].rows[source.rowIndex]
        guard sourceRow.widgets.count > 1 else { return false }
        try moveWidgetIntoNewRowAtomically(
            source: source,
            destinationSectionID: source.sectionID,
            rowInsertionIndex: source.rowIndex + 1
        )
        return true
    }

    /// Duplicates `widgetID` (known or unsupported) with a fresh ephemeral UUID and exact raw-field
    /// copy, inserting immediately after it using 12-column donor allocation when capacity exists, or
    /// creating a new medium row immediately below otherwise.
    @discardableResult
    public func duplicateWidgetWithAllocation(id widgetID: UUID) throws -> UUID {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: nil)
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

    // MARK: - Private Move Implementation

    private struct CrossRowMoveContext {
        let sourceWidths: [Int]
        let sourceRow: DashboardRowDraft
        let sourceIndex: Int
        let destinationWidths: [Int]
        let destinationRow: DashboardRowDraft
        let destinationIndex: Int
        let destination: DashboardRowDraftLocation
        let movedWidget: DashboardWidgetDraft
    }

    private struct NewRowMovePlacement {
        let source: DashboardWidgetDraftLocation
        let sourceWillBeEmpty: Bool
        let destinationSectionIndex: Int
        let rowInsertionIndex: Int
    }

    private func reorderWidgetPreservingSpans(
        source: DashboardWidgetDraftLocation,
        insertionIndex: Int
    ) throws {
        let count = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets.count
        guard (0...count).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: source.widgetID, rawType: "widget", field: nil),
                reason: "insertion index \(insertionIndex) is out of bounds."
            )
        }
        let adjustedIndex =
            insertionIndex > source.widgetIndex ? insertionIndex - 1 : insertionIndex
        guard adjustedIndex != source.widgetIndex else { return }

        var candidate = draft
        let moved = candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.remove(
            at: source.widgetIndex
        )
        candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets.insert(
            moved,
            at: adjustedIndex
        )
        try commitCandidate(candidate, preferredSelection: .widget(source.widgetID))
    }

    private func moveWidgetAcrossRowsWithAllocation(
        source: DashboardWidgetDraftLocation,
        destination: DashboardRowDraftLocation,
        insertionIndex: Int
    ) throws {
        var candidate = draft
        var sourceRow = candidate.sections[source.sectionIndex].rows[source.rowIndex]
        var destinationRow = candidate.sections[destination.sectionIndex].rows[destination.rowIndex]
        let movedWidget = sourceRow.widgets[source.widgetIndex]

        let sourceWidths = try resolveMovableSourceWidths(source: source, sourceRow: sourceRow)
        let destinationWidths = try requireHealthyRowWidths(destinationRow, location: destination)
        try rejectDuplicateOmittedUnsupported(
            movedWidget,
            destinationRow: destinationRow,
            destination: destination
        )

        let moveContext = CrossRowMoveContext(
            sourceWidths: sourceWidths,
            sourceRow: sourceRow,
            sourceIndex: source.widgetIndex,
            destinationWidths: destinationWidths,
            destinationRow: destinationRow,
            destinationIndex: insertionIndex,
            destination: destination,
            movedWidget: movedWidget
        )
        let moveAllocation = try computeCrossRowMove(moveContext)

        sourceRow.widgets.remove(at: source.widgetIndex)
        destinationRow.widgets.insert(movedWidget, at: insertionIndex)
        Self.materializeExplicitSpans(moveAllocation.destination.widths, into: &destinationRow)
        candidate.sections[destination.sectionIndex].rows[destination.rowIndex] = destinationRow

        applySourceRemovalResult(
            moveAllocation.source,
            source: source,
            updatedSourceRow: &sourceRow,
            into: &candidate
        )
        try commitCandidate(candidate, preferredSelection: .widget(movedWidget.id))
    }

    private func moveWidgetIntoNewRowAtomically(
        source: DashboardWidgetDraftLocation,
        destinationSectionID: UUID,
        rowInsertionIndex: Int
    ) throws {
        guard let destSectionIndex = draft.sections.firstIndex(where: { $0.id == destinationSectionID })
        else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: destinationSectionID, sectionID: nil, field: "rows")
            )
        }
        let destSection = draft.sections[destSectionIndex]
        guard (0...destSection.rows.count).contains(rowInsertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .section(id: destSection.id, sectionID: destSection.sectionID, field: "rows"),
                reason: "insertion index \(rowInsertionIndex) is out of bounds."
            )
        }
        var candidate = draft
        var sourceRow = candidate.sections[source.sectionIndex].rows[source.rowIndex]
        let sourceWillBeEmpty = sourceRow.widgets.count == 1
        let isNoOp =
            sourceWillBeEmpty && destSectionIndex == source.sectionIndex
            && (rowInsertionIndex == source.rowIndex || rowInsertionIndex == source.rowIndex + 1)
        if isNoOp { return }
        var movedWidget = sourceRow.widgets[source.widgetIndex]
        if !sourceWillBeEmpty {
            try removeWidgetFromMultiWidgetRowStrict(&sourceRow, at: source.widgetIndex, source: source)
            candidate.sections[source.sectionIndex].rows[source.rowIndex] = sourceRow
        }
        if movedWidget.isConfigurable {
            movedWidget.span = DashboardRowLayoutEngine.totalColumns
            movedWidget.rawObject["span"] = .integer(Int64(DashboardRowLayoutEngine.totalColumns))
        }
        let newRow = DashboardRowDraft(
            height: DashboardRowLayoutEngine.defaultNewRowHeight,
            widgets: [movedWidget]
        )

        let placement = NewRowMovePlacement(
            source: source,
            sourceWillBeEmpty: sourceWillBeEmpty,
            destinationSectionIndex: destSectionIndex,
            rowInsertionIndex: rowInsertionIndex
        )
        insertNewRowAndPruneSource(newRow, placement: placement, into: &candidate)
        try commitCandidate(candidate, preferredSelection: .widget(movedWidget.id))
    }

    private func resolveMovableSourceWidths(
        source: DashboardWidgetDraftLocation,
        sourceRow: DashboardRowDraft
    ) throws -> [Int] {
        let health = DashboardRowLayoutEngine.evaluateHealth(for: sourceRow)
        if case .valid(let widths) = health { return widths }
        if sourceRow.widgets.count == 1 { return [DashboardRowLayoutEngine.totalColumns] }
        let rowLocation = DashboardRowDraftLocation(
            sectionID: source.sectionID,
            sectionKey: source.sectionKey,
            sectionIndex: source.sectionIndex,
            rowID: source.rowID,
            rowIndex: source.rowIndex
        )
        throw DashboardEditError.invalidRowSpans(
            entity: rowEntity(for: rowLocation),
            reason: health.invalidReason ?? "Source row geometry is not safely editable."
        )
    }

    private func rejectDuplicateOmittedUnsupported(
        _ movedWidget: DashboardWidgetDraft,
        destinationRow: DashboardRowDraft,
        destination: DashboardRowDraftLocation
    ) throws {
        let hasOmittedUnsupported = destinationRow.widgets.contains { $0.isUnsupported && $0.span == nil }
        if movedWidget.isUnsupported, movedWidget.span == nil, hasOmittedUnsupported {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: destination),
                reason: "Destination row already contains an unsupported widget with an omitted span."
            )
        }
    }

    private func computeCrossRowMove(
        _ context: CrossRowMoveContext
    ) throws -> DashboardCrossRowMoveAllocation {
        do {
            return try DashboardRowLayoutEngine.allocateCrossRowMove(
                sourceWidths: context.sourceWidths,
                sourceIndex: context.sourceIndex,
                destinationWidths: context.destinationWidths,
                destinationIndex: context.destinationIndex,
                sourceImmutableIndices: DashboardDropTargetEvaluator.immutableWidgetIndices(
                    in: context.sourceRow
                ),
                destinationImmutableIndices: DashboardDropTargetEvaluator.immutableWidgetIndices(
                    in: context.destinationRow
                ),
                movedWidgetFixedSpan: context.movedWidget.isUnsupported ? context.movedWidget.span : nil
            )
        } catch {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: context.destination),
                reason: error.localizedDescription
            )
        }
    }

    private func applySourceRemovalResult(
        _ result: DashboardRowRemovalAllocation,
        source: DashboardWidgetDraftLocation,
        updatedSourceRow: inout DashboardRowDraft,
        into candidate: inout DashboardDocumentDraft
    ) {
        switch result {
        case .rowBecomesEmpty:
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            if candidate.sections[source.sectionIndex].rows.isEmpty {
                candidate.sections.remove(at: source.sectionIndex)
            }
        case .redistributed(let updatedSourceWidths, let recipientIndex):
            if recipientIndex != nil {
                Self.materializeExplicitSpans(updatedSourceWidths, into: &updatedSourceRow)
            }
            candidate.sections[source.sectionIndex].rows[source.rowIndex] = updatedSourceRow
        }
    }

    private func insertNewRowAndPruneSource(
        _ newRow: DashboardRowDraft,
        placement: NewRowMovePlacement,
        into candidate: inout DashboardDocumentDraft
    ) {
        let destSection = placement.destinationSectionIndex
        let rowInsertion = placement.rowInsertionIndex
        guard placement.sourceWillBeEmpty else {
            candidate.sections[destSection].rows.insert(newRow, at: rowInsertion)
            return
        }
        let source = placement.source
        if destSection == source.sectionIndex {
            let adjusted = rowInsertion > source.rowIndex ? rowInsertion - 1 : rowInsertion
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            candidate.sections[destSection].rows.insert(newRow, at: adjusted)
        } else {
            candidate.sections[destSection].rows.insert(newRow, at: rowInsertion)
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
            if candidate.sections[source.sectionIndex].rows.isEmpty {
                candidate.sections.remove(at: source.sectionIndex)
            }
        }
    }
}
