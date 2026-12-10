// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    // MARK: - Section ID Suggestion

    /// Suggests a unique, storage-valid section ID (`^[a-z0-9][a-z0-9_-]{0,63}$`) derived from `title`.
    public func suggestedSectionID(from title: String) -> String {
        let existing = Set(draft.sections.map(\.sectionID))
        return Self.makeUniqueSectionID(from: title, existingIDs: existing)
    }

    /// Pure helper generating a unique valid section ID from a human title.
    public static func makeUniqueSectionID(from title: String, existingIDs: Set<String>) -> String {
        let slug = normalizedSectionSlug(from: title)
        if !existingIDs.contains(slug), DashboardEditValidation.isValidStorageIdentifier(slug) {
            return slug
        }
        for suffix in 2...9999 {
            let suffixText = "-\(suffix)"
            let prefixMax = max(1, 64 - suffixText.count)
            let candidate = "\(String(slug.prefix(prefixMax)))\(suffixText)"
            let isValid =
                !existingIDs.contains(candidate)
                && DashboardEditValidation.isValidStorageIdentifier(candidate)
            if isValid {
                return candidate
            }
        }
        return "section-\(UUID().uuidString.prefix(8).lowercased())"
    }

    private static func normalizedSectionSlug(from title: String) -> String {
        var slug = ""
        var previousWasDash = false
        for scalar in title.lowercased().unicodeScalars {
            let isLowerAlphaNum =
                (scalar >= "a" && scalar <= "z") || (scalar >= "0" && scalar <= "9")
            if isLowerAlphaNum {
                slug.unicodeScalars.append(scalar)
                previousWasDash = false
            } else if scalar == "_" || scalar == "-" {
                if !slug.isEmpty, !previousWasDash {
                    slug.unicodeScalars.append(scalar)
                    previousWasDash = scalar == "-"
                }
            } else if !slug.isEmpty, !previousWasDash {
                slug.append("-")
                previousWasDash = true
            }
        }
        while slug.hasSuffix("-") || slug.hasSuffix("_") {
            slug.removeLast()
        }
        if slug.isEmpty {
            return "section"
        }
        return slug.count > 64 ? String(slug.prefix(64)) : slug
    }

    // MARK: - Row & Section Structural Transactions

    /// Moves `rowID` onto a validated `.newRow` target atomically (pruning an emptied source
    /// section when another section remains).
    public func moveRowAtomically(
        rowID: UUID,
        onto target: DashboardDropTarget
    ) throws {
        guard let source = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        guard case .newRow(let destinationSectionID, let rowInsertionIndex) = target else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: rowEntity(for: source),
                reason: "Rows can only be moved onto row insertion lines."
            )
        }
        guard let destSectionIndex = draft.sections.firstIndex(where: { $0.id == destinationSectionID })
        else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: destinationSectionID, sectionID: nil, field: "rows")
            )
        }
        let destinationCount = draft.sections[destSectionIndex].rows.count
        guard (0...destinationCount).contains(rowInsertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: rowEntity(for: source),
                reason: "destination index \(rowInsertionIndex) is out of bounds."
            )
        }

        if source.sectionIndex == destSectionIndex {
            let adjusted = rowInsertionIndex > source.rowIndex ? rowInsertionIndex - 1 : rowInsertionIndex
            guard adjusted != source.rowIndex else { return }
            try moveRow(rowID: rowID, toSection: destinationSectionID, at: adjusted)
            return
        }
        try moveRow(
            rowID: rowID,
            toSection: destinationSectionID,
            at: rowInsertionIndex,
            pruneEmptySourceSection: true
        )
    }

    /// Moves `rowID` up (`delta = -1`) or down (`delta = +1`) within its section.
    @discardableResult
    public func stepRowPositionInSection(rowID: UUID, delta: Int) throws -> Bool {
        guard delta != 0 else { return false }
        guard let source = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        let count = draft.sections[source.sectionIndex].rows.count
        let destinationIndex = source.rowIndex + delta
        guard (0..<count).contains(destinationIndex), destinationIndex != source.rowIndex else {
            return false
        }
        try moveRow(rowID: rowID, toSection: source.sectionID, at: destinationIndex)
        return true
    }

    /// Removes `rowID` (pruning an emptied section when another section remains) and moves
    /// selection predictably to a surviving sibling widget, row, or section.
    public func removeRowWithSelectionFallback(rowID: UUID) throws {
        guard let source = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        let availability = deleteRowAvailability(id: rowID)
        guard availability.isEnabled else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: rowEntity(for: source),
                reason: availability.disabledReason ?? "cannot remove the last row on the dashboard."
            )
        }

        let nextSelection = resolvePredictableSelectionAfterRowDeletion(source: source)
        var candidate = draft
        if candidate.sections[source.sectionIndex].rows.count == 1 {
            candidate.sections.remove(at: source.sectionIndex)
        } else {
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
        }
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    /// Atomically creates a validated section with a storage-valid unique `sectionID`, non-empty
    /// `title`, one `.medium` row, and one 12-column initial widget, selecting the new widget.
    @discardableResult
    public func createSectionWithInitialWidget(
        sectionID: String,
        title: String,
        initialWidgetType: DashboardWidgetType,
        collapsed: Bool = false,
        at index: Int? = nil
    ) throws -> (sectionID: UUID, widgetID: UUID) {
        let availability = addPaletteWidgetAvailability(initialWidgetType)
        guard availability.isEnabled else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .board(field: "sections"),
                reason: availability.disabledReason
                    ?? "Cannot add another \(initialWidgetType.rawValue) widget."
            )
        }
        let trimmedID = sectionID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard DashboardEditValidation.isValidStorageIdentifier(trimmedID) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .section(id: UUID(), sectionID: trimmedID, field: "id"),
                reason: "Section ID '\(trimmedID)' must match ^[a-z0-9][a-z0-9_-]{0,63}$."
            )
        }
        let initialWidget = DashboardWidgetSeedFactory.makeSeed(
            for: initialWidgetType,
            span: DashboardRowLayoutEngine.totalColumns
        )
        let createdSectionUUID = try addSection(
            sectionID: trimmedID,
            title: title,
            collapsed: collapsed,
            initialRowHeight: DashboardRowLayoutEngine.defaultNewRowHeight,
            initialWidget: initialWidget,
            at: index
        )
        selection = .widget(initialWidget.id)
        return (sectionID: createdSectionUUID, widgetID: initialWidget.id)
    }

    /// Updates a section's display title and optionally its storage-valid unique wire `id`.
    public func renameSectionValidated(
        id sectionUUID: UUID,
        title: String,
        sectionID newSectionID: String? = nil
    ) throws {
        var validatedNewSectionID: String?
        if let newSectionID {
            let trimmed = newSectionID.trimmingCharacters(in: .whitespacesAndNewlines)
            guard DashboardEditValidation.isValidStorageIdentifier(trimmed) else {
                throw DashboardEditError.invalidFieldValue(
                    entity: .section(id: sectionUUID, sectionID: trimmed, field: "id"),
                    reason: "Section ID '\(trimmed)' must match ^[a-z0-9][a-z0-9_-]{0,63}$."
                )
            }
            validatedNewSectionID = trimmed
        }
        try updateSection(id: sectionUUID, sectionID: validatedNewSectionID, title: title)
    }

    /// Moves `sectionID` up (`delta = -1`) or down (`delta = +1`) in the dashboard's section list.
    @discardableResult
    public func stepSectionPosition(sectionID: UUID, delta: Int) throws -> Bool {
        guard delta != 0 else { return false }
        guard let sourceIndex = draft.sections.firstIndex(where: { $0.id == sectionID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: sectionID, sectionID: nil, field: nil)
            )
        }
        let destinationIndex = sourceIndex + delta
        guard (0..<draft.sections.count).contains(destinationIndex), destinationIndex != sourceIndex else {
            return false
        }
        try moveSection(id: sectionID, toIndex: destinationIndex)
        return true
    }

    /// Reorders `sectionID` onto a `.sectionReorder` line target atomically.
    public func moveSectionAtomically(
        sectionID: UUID,
        onto target: DashboardDropTarget
    ) throws {
        guard let sourceIndex = draft.sections.firstIndex(where: { $0.id == sectionID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: sectionID, sectionID: nil, field: nil)
            )
        }
        guard case .sectionReorder(let insertionIndex) = target else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .section(
                    id: sectionID,
                    sectionID: draft.sections[sourceIndex].sectionID,
                    field: nil
                ),
                reason: "Sections can only be moved onto section reorder lines."
            )
        }
        guard (0...draft.sections.count).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "sections"),
                reason: "destination index \(insertionIndex) is out of bounds."
            )
        }
        let adjusted = insertionIndex > sourceIndex ? insertionIndex - 1 : insertionIndex
        guard adjusted != sourceIndex else { return }
        try moveSection(id: sectionID, toIndex: adjusted)
    }

    /// Removes `sectionID` (disabled on the last section) and updates selection predictably to the
    /// nearest surviving section or widget.
    public func removeSectionWithSelectionFallback(sectionID: UUID) throws {
        guard let index = draft.sections.firstIndex(where: { $0.id == sectionID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: sectionID, sectionID: nil, field: nil)
            )
        }
        let availability = deleteSectionAvailability(id: sectionID)
        guard availability.isEnabled else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .section(
                    id: sectionID,
                    sectionID: draft.sections[index].sectionID,
                    field: nil
                ),
                reason: availability.disabledReason ?? "cannot remove the last section on the dashboard."
            )
        }

        let nextSelection = resolvePredictableSelectionAfterSectionDeletion(sectionIndex: index)
        var candidate = draft
        candidate.sections.remove(at: index)
        try commitCandidate(candidate, preferredSelection: nextSelection)
    }

    // MARK: - Private Selection Fallbacks

    private func resolvePredictableSelectionAfterRowDeletion(
        source: DashboardRowDraftLocation
    ) -> DashboardEditSelection {
        let deletedRow = draft.sections[source.sectionIndex].rows[source.rowIndex]
        let deletedWidgetIDs = Set(deletedRow.widgets.map(\.id))
        let sectionWillBeEmpty = draft.sections[source.sectionIndex].rows.count == 1
        let affected: Bool
        switch selection {
        case .row(let id):
            affected = id == source.rowID
        case .widget(let id):
            affected = deletedWidgetIDs.contains(id)
        case .section(let id):
            affected = sectionWillBeEmpty && id == source.sectionID
        case .board, .variable, .namedQuery, .namedFormula:
            affected = false
        }
        guard affected else { return selection }
        return fallbackSelectionOutsideRow(
            sectionIndex: source.sectionIndex,
            rowIndex: source.rowIndex
        )
    }

    private func resolvePredictableSelectionAfterSectionDeletion(
        sectionIndex: Int
    ) -> DashboardEditSelection {
        let deletedSection = draft.sections[sectionIndex]
        let deletedRowIDs = Set(deletedSection.rows.map(\.id))
        let deletedWidgetIDs = Set(deletedSection.rows.flatMap { $0.widgets.map(\.id) })
        let affected: Bool
        switch selection {
        case .section(let id):
            affected = id == deletedSection.id
        case .row(let id):
            affected = deletedRowIDs.contains(id)
        case .widget(let id):
            affected = deletedWidgetIDs.contains(id)
        case .board, .variable, .namedQuery, .namedFormula:
            affected = false
        }
        guard affected, draft.sections.count > 1 else {
            return affected ? .board : selection
        }
        let siblingIndex = sectionIndex > 0 ? sectionIndex - 1 : 1
        let siblingSection = draft.sections[siblingIndex]
        if let widget = siblingSection.rows.first?.widgets.first {
            return .widget(widget.id)
        }
        return .section(siblingSection.id)
    }
}
