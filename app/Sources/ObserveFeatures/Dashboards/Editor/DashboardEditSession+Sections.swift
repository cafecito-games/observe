// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    /// Atomically adds a new section containing an initial row and widget so the board never
    /// contains an empty section or row.
    @discardableResult
    public func addSection(
        sectionID: String,
        title: String,
        collapsed: Bool = false,
        initialRowHeight: DashboardRowHeight = .medium,
        initialWidget: DashboardWidgetDraft,
        at index: Int? = nil
    ) throws -> UUID {
        let newSectionUUID = UUID()
        let validatedSectionID = try DashboardEditValidation.requireIdentifier(
            sectionID,
            entity: .section(id: newSectionUUID, sectionID: sectionID, field: "id")
        )
        guard !draft.sections.contains(where: { $0.sectionID == validatedSectionID }) else {
            throw DashboardEditError.duplicateIdentifier(
                entity: .section(id: newSectionUUID, sectionID: validatedSectionID, field: "id"),
                identifier: validatedSectionID
            )
        }
        let validatedTitle = try DashboardEditValidation.requireNonEmptyString(
            title,
            entity: .section(id: newSectionUUID, sectionID: validatedSectionID, field: "title")
        )
        let insertionIndex = index ?? draft.sections.count
        guard (0...draft.sections.count).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "sections"),
                reason: "insertion index \(insertionIndex) is out of bounds."
            )
        }
        try ensureWidgetIDIsUnused(initialWidget)

        let initialRow = DashboardRowDraft(height: initialRowHeight, widgets: [initialWidget])
        _ = try initialRow.resolveEffectiveSpans(sectionID: validatedSectionID, rowIndex: 0)

        let newSection = DashboardSectionDraft(
            id: newSectionUUID,
            sectionID: validatedSectionID,
            title: validatedTitle,
            collapsed: collapsed,
            rows: [initialRow]
        )
        var candidate = draft
        candidate.sections.insert(newSection, at: insertionIndex)
        try commitCandidate(candidate)
        return newSectionUUID
    }

    /// Updates a section's wire `id`, display `title`, and/or `collapsed` default while
    /// preserving unrecognized sibling keys in the section object.
    public func updateSection(
        id: UUID,
        sectionID newSectionID: String? = nil,
        title newTitle: String? = nil,
        collapsed newCollapsed: Bool? = nil
    ) throws {
        guard let index = draft.sections.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: id, sectionID: nil, field: nil)
            )
        }
        var updated = draft.sections[index]
        try applySectionIDUpdate(newSectionID, to: &updated)
        try applySectionTitleUpdate(newTitle, to: &updated)
        if let newCollapsed, newCollapsed != updated.collapsed {
            updated.collapsed = newCollapsed
            if newCollapsed {
                updated.rawObject["collapsed"] = .bool(true)
            } else {
                updated.rawObject.removeValue(forKey: "collapsed")
            }
        }
        guard updated != draft.sections[index] else { return }
        var candidate = draft
        candidate.sections[index] = updated
        try commitCandidate(candidate)
    }

    /// Reorders a section while keeping ephemeral UUIDs for the section and all nested rows/widgets.
    public func moveSection(id: UUID, toIndex destinationIndex: Int) throws {
        guard let currentIndex = draft.sections.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: id, sectionID: nil, field: nil)
            )
        }
        guard (0..<draft.sections.count).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .section(id: id, sectionID: draft.sections[currentIndex].sectionID, field: nil),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        guard currentIndex != destinationIndex else { return }

        var candidate = draft
        let section = candidate.sections.remove(at: currentIndex)
        candidate.sections.insert(section, at: destinationIndex)
        try commitCandidate(candidate)
    }

    /// Removes a section by ephemeral UUID, rejecting deletion of the last section on the board.
    public func removeSection(id: UUID) throws {
        guard let index = draft.sections.firstIndex(where: { $0.id == id }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: id, sectionID: nil, field: nil)
            )
        }
        guard draft.sections.count > 1 else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .section(id: id, sectionID: draft.sections[index].sectionID, field: nil),
                reason: "cannot remove the last section on the dashboard."
            )
        }
        var candidate = draft
        candidate.sections.remove(at: index)
        try commitCandidate(candidate)
    }

    private func applySectionIDUpdate(
        _ newSectionID: String?,
        to updated: inout DashboardSectionDraft
    ) throws {
        guard let newSectionID else { return }
        let validatedID = try DashboardEditValidation.requireIdentifier(
            newSectionID,
            entity: .section(id: updated.id, sectionID: updated.sectionID, field: "id")
        )
        if draft.sections.contains(where: { $0.id != updated.id && $0.sectionID == validatedID }) {
            throw DashboardEditError.duplicateIdentifier(
                entity: .section(id: updated.id, sectionID: validatedID, field: "id"),
                identifier: validatedID
            )
        }
        guard validatedID != updated.sectionID else { return }
        updated.sectionID = validatedID
        updated.rawObject["id"] = .string(validatedID)
    }

    private func applySectionTitleUpdate(
        _ newTitle: String?,
        to updated: inout DashboardSectionDraft
    ) throws {
        guard let newTitle else { return }
        let validatedTitle = try DashboardEditValidation.requireNonEmptyString(
            newTitle,
            entity: .section(id: updated.id, sectionID: updated.sectionID, field: "title")
        )
        guard validatedTitle != updated.title else { return }
        updated.title = validatedTitle
        updated.rawObject["title"] = .string(validatedTitle)
    }
}
