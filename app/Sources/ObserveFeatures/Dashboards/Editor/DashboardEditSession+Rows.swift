// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    private struct AdjacentResizeContext {
        let leftIndex: Int
        let rightIndex: Int
        let deltaColumns: Int
        let effectiveSpans: [Int]
        let rowLocation: DashboardRowDraftLocation
    }

    /// Atomically adds a new row containing an initial widget into `sectionID`.
    @discardableResult
    public func addRow(
        inSection sectionID: UUID,
        height: DashboardRowHeight = .medium,
        widget: DashboardWidgetDraft,
        at index: Int? = nil
    ) throws -> UUID {
        guard let sectionIndex = draft.sections.firstIndex(where: { $0.id == sectionID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: sectionID, sectionID: nil, field: nil)
            )
        }
        let section = draft.sections[sectionIndex]
        let insertionIndex = index ?? section.rows.count
        guard (0...section.rows.count).contains(insertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .section(id: section.id, sectionID: section.sectionID, field: "rows"),
                reason: "insertion index \(insertionIndex) is out of bounds."
            )
        }
        try ensureWidgetIDIsUnused(widget)

        let newRow = DashboardRowDraft(height: height, widgets: [widget])
        _ = try newRow.resolveEffectiveSpans(sectionID: section.sectionID, rowIndex: insertionIndex)

        var candidate = draft
        candidate.sections[sectionIndex].rows.insert(newRow, at: insertionIndex)
        try commitCandidate(candidate)
        return newRow.id
    }

    /// Updates a row's named height (`compact`, `medium`, or `tall`) while preserving unknown keys.
    public func setRowHeight(rowID: UUID, height: DashboardRowHeight) throws {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "height")
            )
        }
        var row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        guard row.height != height else { return }

        row.height = height
        row.rawObject["height"] = .string(height.rawValue)

        var candidate = draft
        candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex] = row
        try commitCandidate(candidate)
    }

    /// Moves a row within its section or into another section while preserving all ephemeral UUIDs.
    public func moveRow(
        rowID: UUID,
        toSection destinationSectionID: UUID,
        at destinationIndex: Int,
        pruneEmptySourceSection: Bool = false
    ) throws {
        guard let source = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        guard
            let destinationSectionIndex = draft.sections.firstIndex(where: {
                $0.id == destinationSectionID
            })
        else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: destinationSectionID, sectionID: nil, field: nil)
            )
        }

        if source.sectionIndex == destinationSectionIndex {
            try reorderRowWithinSection(source: source, destinationIndex: destinationIndex)
            return
        }
        try moveRowAcrossSections(
            source: source,
            destinationSectionIndex: destinationSectionIndex,
            destinationIndex: destinationIndex,
            pruneEmptySourceSection: pruneEmptySourceSection
        )
    }

    /// Removes a row by ephemeral UUID, failing closed if it would leave an empty section
    /// (unless `pruneEmptySection` is `true` and another section exists) or an empty board.
    public func removeRow(rowID: UUID, pruneEmptySection: Bool = false) throws {
        guard let source = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        let section = draft.sections[source.sectionIndex]
        let sectionWouldBeEmpty = section.rows.count == 1
        if sectionWouldBeEmpty {
            guard pruneEmptySection, draft.sections.count > 1 else {
                let message =
                    "cannot remove the only row in section '\(section.sectionID)' "
                    + "without leaving an empty section or board."
                throw DashboardEditError.structuralInvariantViolation(
                    entity: .section(id: section.id, sectionID: section.sectionID, field: "rows"),
                    reason: message
                )
            }
        }

        var candidate = draft
        if sectionWouldBeEmpty {
            candidate.sections.remove(at: source.sectionIndex)
        } else {
            candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
        }
        try commitCandidate(candidate)
    }

    /// Atomically applies explicit or omitted spans to widgets in `rowID` and verifies 12-column
    /// invariants. Rejects altering an unsupported widget's span and leaves untouched rows intact.
    public func setRowSpans(rowID: UUID, spans: [UUID: Int?]) throws {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }
        var row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        try validateSpanTargets(spans, in: row)
        let changed = try applySpans(spans, to: &row)
        guard changed else { return }

        _ = try row.resolveEffectiveSpans(
            sectionID: rowLocation.sectionKey,
            rowIndex: rowLocation.rowIndex
        )
        var candidate = draft
        candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex] = row
        try commitCandidate(candidate)
    }

    /// Atomically transfers `deltaColumns` between `leftWidgetID` and its immediate right neighbor.
    public func resizeAdjacentWidgets(
        rowID: UUID,
        leftWidgetID: UUID,
        deltaColumns: Int
    ) throws {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }
        var row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        guard let leftIndex = row.widgets.firstIndex(where: { $0.id == leftWidgetID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: leftWidgetID, rawType: "unknown", field: "span")
            )
        }
        let rightIndex = leftIndex + 1
        guard rightIndex < row.widgets.count else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: rowLocation),
                reason: "widget has no adjacent right neighbor to resize against."
            )
        }

        let effectiveSpans = try row.resolveEffectiveSpans(
            sectionID: rowLocation.sectionKey,
            rowIndex: rowLocation.rowIndex
        )
        guard deltaColumns != 0 else { return }
        let context = AdjacentResizeContext(
            leftIndex: leftIndex,
            rightIndex: rightIndex,
            deltaColumns: deltaColumns,
            effectiveSpans: effectiveSpans,
            rowLocation: rowLocation
        )
        try applyAdjacentResize(to: &row, context: context)
        var candidate = draft
        candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex] = row
        try commitCandidate(candidate)
    }

    // MARK: - Private & Shared Helpers

    private func reorderRowWithinSection(
        source: DashboardRowDraftLocation,
        destinationIndex: Int
    ) throws {
        let rowCount = draft.sections[source.sectionIndex].rows.count
        guard (0..<rowCount).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: rowEntity(for: source),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        guard source.rowIndex != destinationIndex else { return }

        var candidate = draft
        let movedRow = candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
        candidate.sections[source.sectionIndex].rows.insert(movedRow, at: destinationIndex)
        try commitCandidate(candidate)
    }

    private func moveRowAcrossSections(
        source: DashboardRowDraftLocation,
        destinationSectionIndex: Int,
        destinationIndex: Int,
        pruneEmptySourceSection: Bool
    ) throws {
        let destinationCount = draft.sections[destinationSectionIndex].rows.count
        guard (0...destinationCount).contains(destinationIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: rowEntity(for: source),
                reason: "destination index \(destinationIndex) is out of bounds."
            )
        }
        let sourceWouldBeEmpty = draft.sections[source.sectionIndex].rows.count == 1
        if sourceWouldBeEmpty, !pruneEmptySourceSection {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .section(id: source.sectionID, sectionID: source.sectionKey, field: "rows"),
                reason: "moving the only row out of section '\(source.sectionKey)' would leave it empty."
            )
        }
        var candidate = draft
        let movedRow = candidate.sections[source.sectionIndex].rows.remove(at: source.rowIndex)
        candidate.sections[destinationSectionIndex].rows.insert(movedRow, at: destinationIndex)
        if sourceWouldBeEmpty {
            candidate.sections.remove(at: source.sectionIndex)
        }
        try commitCandidate(candidate)
    }

    private func validateSpanTargets(_ spans: [UUID: Int?], in row: DashboardRowDraft) throws {
        let existingIDs = Set(row.widgets.map(\.id))
        for requestedID in spans.keys where !existingIDs.contains(requestedID) {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: requestedID, rawType: "unknown", field: "span")
            )
        }
    }

    private func applySpans(_ spans: [UUID: Int?], to row: inout DashboardRowDraft) throws -> Bool {
        var changed = false
        for index in row.widgets.indices {
            let widget = row.widgets[index]
            guard let targetSpan = spans[widget.id], targetSpan != widget.span else { continue }
            guard widget.isConfigurable else {
                throw DashboardEditError.unsupportedWidgetNotConfigurable(
                    widgetID: widget.id,
                    rawType: widget.rawType
                )
            }
            if let explicit = targetSpan, !(1...DashboardDocument.rowColumns).contains(explicit) {
                throw DashboardEditError.invalidFieldValue(
                    entity: .widget(id: widget.id, rawType: widget.rawType, field: "span"),
                    reason: "must be between 1 and \(DashboardDocument.rowColumns) (got \(explicit))."
                )
            }
            row.widgets[index].span = targetSpan
            if let explicit = targetSpan {
                row.widgets[index].rawObject["span"] = .integer(Int64(explicit))
            } else {
                row.widgets[index].rawObject.removeValue(forKey: "span")
            }
            changed = true
        }
        return changed
    }

    private func applyAdjacentResize(
        to row: inout DashboardRowDraft,
        context: AdjacentResizeContext
    ) throws {
        let leftWidget = row.widgets[context.leftIndex]
        let rightWidget = row.widgets[context.rightIndex]
        guard leftWidget.isConfigurable else {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: leftWidget.id,
                rawType: leftWidget.rawType
            )
        }
        guard rightWidget.isConfigurable else {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: rightWidget.id,
                rawType: rightWidget.rawType
            )
        }
        let newLeftSpan = context.effectiveSpans[context.leftIndex] + context.deltaColumns
        let newRightSpan = context.effectiveSpans[context.rightIndex] - context.deltaColumns
        guard newLeftSpan >= 1, newRightSpan >= 1 else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: context.rowLocation),
                reason: "adjacent widgets must each retain at least 1 column."
            )
        }
        for index in row.widgets.indices where row.widgets[index].isConfigurable {
            let assigned =
                index == context.leftIndex
                ? newLeftSpan
                : (index == context.rightIndex ? newRightSpan : context.effectiveSpans[index])
            row.widgets[index].span = assigned
            row.widgets[index].rawObject["span"] = .integer(Int64(assigned))
        }
        let verifiedSpans = try row.resolveEffectiveSpans(
            sectionID: context.rowLocation.sectionKey,
            rowIndex: context.rowLocation.rowIndex
        )
        guard verifiedSpans.reduce(0, +) == DashboardDocument.rowColumns else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: context.rowLocation),
                reason: "resized row spans must sum to \(DashboardDocument.rowColumns) columns."
            )
        }
    }

    internal func rowEntity(for location: DashboardRowDraftLocation) -> DashboardEditEntityRef {
        .row(
            id: location.rowID,
            sectionID: location.sectionKey,
            rowIndex: location.rowIndex,
            field: "widgets"
        )
    }

    internal func ensureWidgetIDIsUnused(_ widget: DashboardWidgetDraft) throws {
        guard Self.location(forWidgetID: widget.id, in: draft) == nil else {
            throw DashboardEditError.duplicateIdentifier(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                identifier: widget.id.uuidString
            )
        }
    }
}
