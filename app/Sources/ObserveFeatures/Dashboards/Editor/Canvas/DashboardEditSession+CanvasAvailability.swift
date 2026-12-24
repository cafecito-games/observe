// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Availability and user-facing explanation for structural actions that must fail closed at board
/// boundaries (last widget, last section, max log streams, opaque fixed-span widgets, unsafe rows).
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
    /// Maximum number of `log_stream` widgets permitted on a single dashboard.
    public nonisolated static let maxLogStreamWidgets: Int =
        DashboardDropTargetEvaluator.maxLogStreamWidgets

    /// Number of `log_stream` widgets currently present on the board.
    public var logStreamWidgetCount: Int {
        DashboardDropTargetEvaluator.logStreamCount(in: draft)
    }

    /// Evaluates whether adding a new widget of `widgetType` is permitted under board schema limits.
    public func addPaletteWidgetAvailability(
        _ widgetType: DashboardWidgetType
    ) -> DashboardStructuralActionAvailability {
        if widgetType == .logStream, logStreamWidgetCount >= Self.maxLogStreamWidgets {
            return .disabled(
                "A dashboard can contain at most \(Self.maxLogStreamWidgets) live log stream widgets."
            )
        }
        return .enabled
    }

    /// Evaluates whether `widgetID` can be duplicated while maintaining 12-column, opaque-widget,
    /// and board schema invariants.
    public func duplicateWidgetAvailability(id widgetID: UUID) -> DashboardStructuralActionAvailability {
        guard let source = location(forWidgetID: widgetID) else {
            return .disabled("Widget no longer exists.")
        }
        let sourceRow = draft.sections[source.sectionIndex].rows[source.rowIndex]
        let original = sourceRow.widgets[source.widgetIndex]
        if let knownType = original.kind.knownType {
            let addCheck = addPaletteWidgetAvailability(knownType)
            if !addCheck.isEnabled { return addCheck }
        }
        let requiredColumns =
            original.isUnsupported
            ? (original.span ?? DashboardRowLayoutEngine.minimumWidgetSpan)
            : DashboardRowLayoutEngine.minimumWidgetSpan
        let canInsertInRow = DashboardDropTargetEvaluator.rowCanAcceptInsertion(
            sourceRow,
            requiredColumns: requiredColumns,
            isUnsupportedOmittedSpan: original.isUnsupported && original.span == nil
        )
        if canInsertInRow || DashboardDropTargetEvaluator.canPlaceAloneInNewRow(original) {
            return .enabled
        }
        return .disabled(
            "Cannot duplicate unsupported widget '\(original.rawType)' with fixed span "
                + "\(original.span ?? 0) because this row has insufficient donor columns and a "
                + "new row requires 12 columns."
        )
    }

    /// Evaluates whether `widgetID` can be moved out of its current row into a new 12-column row.
    public func moveWidgetToNewRowAvailability(
        id widgetID: UUID
    ) -> DashboardStructuralActionAvailability {
        guard let source = location(forWidgetID: widgetID) else {
            return .disabled("Widget no longer exists.")
        }
        let sourceRow = draft.sections[source.sectionIndex].rows[source.rowIndex]
        guard sourceRow.widgets.count > 1 else {
            return .disabled("Widget is already in its own row.")
        }
        guard DashboardRowLayoutEngine.evaluateHealth(for: sourceRow).isValid else {
            return .disabled("Source row geometry is not safely editable.")
        }
        let widget = sourceRow.widgets[source.widgetIndex]
        guard DashboardDropTargetEvaluator.canPlaceAloneInNewRow(widget) else {
            return .disabled(
                "Unsupported widget '\(widget.rawType)' has fixed span \(widget.span ?? 0) and "
                    + "cannot occupy a 12-column row alone."
            )
        }
        return .enabled
    }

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
                for widget in row.widgets {
                    let readiness = DashboardWidgetConfigurationReadiness.evaluate(
                        widget,
                        boardProject: draft.project
                    )
                    if readiness.needsConfiguration {
                        result.append(widget)
                    }
                }
            }
        }
        return result
    }
}
