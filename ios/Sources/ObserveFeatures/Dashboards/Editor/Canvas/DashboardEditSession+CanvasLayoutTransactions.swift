// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Availability and user-facing explanation for structural delete/resize actions that must fail
/// closed at board boundaries (last widget, last section, unsafe legacy row).
public struct DashboardStructuralActionAvailability: Sendable, Hashable {
    public let isEnabled: Bool
    public let disabledReason: String?

    public static let enabled = DashboardStructuralActionAvailability(
        isEnabled: true,
        disabledReason: nil
    )

    public static func disabled(_ reason: String) -> DashboardStructuralActionAvailability {
        DashboardStructuralActionAvailability(isEnabled: false, disabledReason: reason)
    }
}

extension DashboardEditSession {
    // MARK: - Boundary Availability & Diagnostics

    /// Evaluates whether deleting `widgetID` is permitted, returning an explanation when disabled.
    public func deleteWidgetAvailability(id widgetID: UUID) -> DashboardStructuralActionAvailability {
        guard location(forWidgetID: widgetID) != nil else {
            return .disabled("Widget no longer exists.")
        }
        guard draft.widgetCount > 1 else {
            return .disabled("A dashboard must contain at least one widget.")
        }
        return .enabled
    }

    /// Evaluates whether deleting `rowID` is permitted, returning an explanation when disabled.
    public func deleteRowAvailability(id rowID: UUID) -> DashboardStructuralActionAvailability {
        guard let source = location(forRowID: rowID) else {
            return .disabled("Row no longer exists.")
        }
        let section = draft.sections[source.sectionIndex]
        if draft.sections.count == 1 && section.rows.count == 1 {
            return .disabled("Cannot delete the last row on the dashboard.")
        }
        return .enabled
    }

    /// Evaluates whether deleting `sectionID` is permitted, returning an explanation when disabled.
    public func deleteSectionAvailability(id sectionID: UUID) -> DashboardStructuralActionAvailability {
        guard draft.sections.contains(where: { $0.id == sectionID }) else {
            return .disabled("Section no longer exists.")
        }
        guard draft.sections.count > 1 else {
            return .disabled("A dashboard must contain at least one section.")
        }
        return .enabled
    }

    /// Evaluates the 12-column geometry health of `rowID`.
    public func rowGeometryHealth(forRowID rowID: UUID) -> DashboardRowGeometryHealth {
        guard let source = location(forRowID: rowID) else {
            return .invalid(reason: "Row no longer exists.")
        }
        let row = draft.sections[source.sectionIndex].rows[source.rowIndex]
        return DashboardRowLayoutEngine.evaluateHealth(for: row)
    }

    /// Returns all widget drafts currently needing required query/field configuration.
    public var widgetsNeedingConfiguration: [DashboardWidgetDraft] {
        var result: [DashboardWidgetDraft] = []
        for section in draft.sections {
            for row in section.rows {
                for widget in row.widgets
                where DashboardWidgetConfigurationReadiness.evaluate(widget).needsConfiguration {
                    result.append(widget)
                }
            }
        }
        return result
    }

    // MARK: - Divider Resize Transaction

    /// Commits a validated divider resize between `leftWidgetID` and `rightWidgetID` in `rowID` as
    /// one atomic edit transaction, materializing explicit spans on that row only when delta != 0.
    @discardableResult
    public func commitDividerResize(
        rowID: UUID,
        leftWidgetID: UUID,
        rightWidgetID: UUID,
        proposedDelta: Int
    ) throws -> DashboardDividerTransferResult {
        let context = try resolveDividerContext(
            rowID: rowID,
            leftWidgetID: leftWidgetID,
            rightWidgetID: rightWidgetID
        )
        let transfer = try DashboardRowLayoutEngine.transferDivider(
            widths: context.startingWidths,
            dividerIndex: context.leftIndex,
            proposedDelta: proposedDelta,
            immutableIndices: context.immutableIndices
        )
        guard transfer.didChange else { return transfer }

        var row = context.row
        Self.materializeExplicitSpans(transfer.widths, into: &row)
        var candidate = draft
        candidate.sections[context.rowLocation.sectionIndex].rows[context.rowLocation.rowIndex] = row
        try commitCandidate(candidate)
        return transfer
    }

    // MARK: - Palette Tap-to-Add & Drop Transactions

    /// Adds a new widget of `widgetType` from the palette using deterministic tap-to-add placement.
    @discardableResult
    public func tapAddPaletteWidget(_ widgetType: DashboardWidgetType) throws -> UUID {
        let target = try resolveTapAddTarget()
        return try dropPaletteWidget(widgetType, onto: target)
    }

    /// Drops a new palette widget onto a validated line target in one atomic edit transaction and
    /// selects the newly created widget.
    @discardableResult
    public func dropPaletteWidget(
        _ widgetType: DashboardWidgetType,
        onto target: DashboardDropTarget
    ) throws -> UUID {
        switch target {
        case .inRowWidgetSlot(let sectionID, let rowID, let insertionIndex):
            return try insertPaletteWidgetInRow(
                widgetType,
                sectionID: sectionID,
                rowID: rowID,
                insertionIndex: insertionIndex
            )
        case .newRow(let sectionID, let rowInsertionIndex):
            return try insertPaletteWidgetInNewRow(
                widgetType,
                sectionID: sectionID,
                rowInsertionIndex: rowInsertionIndex
            )
        case .sectionReorder:
            throw DashboardEditError.structuralInvariantViolation(
                entity: .board(field: "sections"),
                reason: "Cannot drop a widget onto a section reorder line."
            )
        }
    }

    // MARK: - Shared Internal Helpers

    internal static func materializeExplicitSpans(
        _ widths: [Int],
        into row: inout DashboardRowDraft
    ) {
        guard widths.count == row.widgets.count else { return }
        for index in row.widgets.indices where row.widgets[index].isConfigurable {
            let width = widths[index]
            row.widgets[index].span = width
            row.widgets[index].rawObject["span"] = .integer(Int64(width))
        }
    }

    // MARK: - Private Helpers

    private struct DividerResizeContext {
        let rowLocation: DashboardRowDraftLocation
        let row: DashboardRowDraft
        let leftIndex: Int
        let startingWidths: [Int]
        let immutableIndices: Set<Int>
    }

    private func resolveDividerContext(
        rowID: UUID,
        leftWidgetID: UUID,
        rightWidgetID: UUID
    ) throws -> DividerResizeContext {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }
        let row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        guard let leftIndex = row.widgets.firstIndex(where: { $0.id == leftWidgetID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: leftWidgetID, rawType: "unknown", field: "span")
            )
        }
        let rightIndex = leftIndex + 1
        guard rightIndex < row.widgets.count, row.widgets[rightIndex].id == rightWidgetID else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: rightWidgetID, rawType: "unknown", field: "span")
            )
        }
        let health = DashboardRowLayoutEngine.evaluateHealth(for: row)
        guard case .valid(let startingWidths) = health else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: rowLocation),
                reason: health.invalidReason ?? "Row geometry is not safely editable."
            )
        }
        let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: row)
        if immutable.contains(leftIndex) {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: row.widgets[leftIndex].id,
                rawType: row.widgets[leftIndex].rawType
            )
        }
        if immutable.contains(rightIndex) {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: row.widgets[rightIndex].id,
                rawType: row.widgets[rightIndex].rawType
            )
        }
        return DividerResizeContext(
            rowLocation: rowLocation,
            row: row,
            leftIndex: leftIndex,
            startingWidths: startingWidths,
            immutableIndices: immutable
        )
    }

    private func resolveTapAddTarget() throws -> DashboardDropTarget {
        switch selection {
        case .widget(let widgetID):
            if let source = location(forWidgetID: widgetID) {
                let row = draft.sections[source.sectionIndex].rows[source.rowIndex]
                if DashboardDropTargetEvaluator.rowCanAcceptInsertion(row) {
                    return .inRowWidgetSlot(
                        sectionID: source.sectionID,
                        rowID: source.rowID,
                        insertionIndex: source.widgetIndex + 1
                    )
                }
                return .newRow(sectionID: source.sectionID, rowInsertionIndex: source.rowIndex + 1)
            }
        case .row(let rowID):
            if let source = location(forRowID: rowID) {
                let row = draft.sections[source.sectionIndex].rows[source.rowIndex]
                if DashboardDropTargetEvaluator.rowCanAcceptInsertion(row) {
                    return .inRowWidgetSlot(
                        sectionID: source.sectionID,
                        rowID: source.rowID,
                        insertionIndex: row.widgets.count
                    )
                }
                return .newRow(sectionID: source.sectionID, rowInsertionIndex: source.rowIndex + 1)
            }
        case .section(let sectionID):
            if let section = draft.sections.first(where: { $0.id == sectionID }) {
                return .newRow(sectionID: section.id, rowInsertionIndex: section.rows.count)
            }
        case .board, .variable, .namedQuery, .namedFormula:
            break
        }

        guard let lastSection = draft.sections.last else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .board(field: "sections"),
                reason: "dashboard has no sections."
            )
        }
        return .newRow(sectionID: lastSection.id, rowInsertionIndex: lastSection.rows.count)
    }

    private func insertPaletteWidgetInRow(
        _ widgetType: DashboardWidgetType,
        sectionID: UUID,
        rowID: UUID,
        insertionIndex: Int
    ) throws -> UUID {
        guard let rowLocation = location(forRowID: rowID), rowLocation.sectionID == sectionID else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: "widgets")
            )
        }
        var row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        let health = DashboardRowLayoutEngine.evaluateHealth(for: row)
        guard case .valid(let startingWidths) = health else {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: rowLocation),
                reason: health.invalidReason ?? "Row geometry is not safely editable."
            )
        }
        let immutable = DashboardDropTargetEvaluator.immutableWidgetIndices(in: row)
        let allocation: DashboardRowInsertionAllocation
        do {
            allocation = try DashboardRowLayoutEngine.allocateInsertion(
                into: startingWidths,
                at: insertionIndex,
                requestedColumns: DashboardRowLayoutEngine.defaultPaletteInsertWidth,
                immutableIndices: immutable
            )
        } catch {
            throw DashboardEditError.invalidRowSpans(
                entity: rowEntity(for: rowLocation),
                reason: error.localizedDescription
            )
        }

        let newWidget = DashboardWidgetSeedFactory.makeSeed(
            for: widgetType,
            span: allocation.allocatedWidth
        )
        try ensureWidgetIDIsUnused(newWidget)
        row.widgets.insert(newWidget, at: insertionIndex)
        Self.materializeExplicitSpans(allocation.widths, into: &row)

        var candidate = draft
        candidate.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex] = row
        try commitCandidate(candidate, preferredSelection: .widget(newWidget.id))
        return newWidget.id
    }

    private func insertPaletteWidgetInNewRow(
        _ widgetType: DashboardWidgetType,
        sectionID: UUID,
        rowInsertionIndex: Int
    ) throws -> UUID {
        guard let sectionIndex = draft.sections.firstIndex(where: { $0.id == sectionID }) else {
            throw DashboardEditError.entityNotFound(
                entity: .section(id: sectionID, sectionID: nil, field: "rows")
            )
        }
        let section = draft.sections[sectionIndex]
        guard (0...section.rows.count).contains(rowInsertionIndex) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .section(id: section.id, sectionID: section.sectionID, field: "rows"),
                reason: "insertion index \(rowInsertionIndex) is out of bounds."
            )
        }
        let newWidget = DashboardWidgetSeedFactory.makeSeed(
            for: widgetType,
            span: DashboardRowLayoutEngine.totalColumns
        )
        try ensureWidgetIDIsUnused(newWidget)
        let newRow = DashboardRowDraft(
            height: DashboardRowLayoutEngine.defaultNewRowHeight,
            widgets: [newWidget]
        )
        var candidate = draft
        candidate.sections[sectionIndex].rows.insert(newRow, at: rowInsertionIndex)
        try commitCandidate(candidate, preferredSelection: .widget(newWidget.id))
        return newWidget.id
    }
}
