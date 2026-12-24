// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Deterministic structural summary of unpublished edits in a ``DashboardEditSession``.
///
/// Counts every changed board setting, variable, named query, named formula, section, row, and
/// widget strictly once by ephemeral identity. A move counts as a single changed item rather
/// than a cascade of positional updates.
public struct DashboardEditStructuralSummary: Sendable, Hashable {
    public static let empty = DashboardEditStructuralSummary()

    private struct EntitySummarySpec {
        let singular: String
        let plural: String
        let added: Int
        let removed: Int
        let modified: Int
        let moved: Int
    }

    /// Sorted names of changed top-level board settings (`title`, `project`, `range`, `refresh`, `glance`, etc.).
    public let changedBoardSettings: [String]

    public let variablesAdded: Int
    public let variablesRemoved: Int
    public let variablesModified: Int
    public let variablesMoved: Int

    public let namedQueriesAdded: Int
    public let namedQueriesRemoved: Int
    public let namedQueriesModified: Int

    public let namedFormulasAdded: Int
    public let namedFormulasRemoved: Int
    public let namedFormulasModified: Int

    public let sectionsAdded: Int
    public let sectionsRemoved: Int
    public let sectionsModified: Int
    public let sectionsMoved: Int

    public let rowsAdded: Int
    public let rowsRemoved: Int
    public let rowsModified: Int
    public let rowsMoved: Int

    public let widgetsAdded: Int
    public let widgetsRemoved: Int
    public let widgetsModified: Int
    public let widgetsMoved: Int

    /// Total user-facing changed-item count (each changed entity counted strictly once).
    public var changedItemCount: Int {
        changedBoardSettings.count
            + variablesAdded + variablesRemoved + variablesModified + variablesMoved
            + namedQueriesAdded + namedQueriesRemoved + namedQueriesModified
            + namedFormulasAdded + namedFormulasRemoved + namedFormulasModified
            + sectionsAdded + sectionsRemoved + sectionsModified + sectionsMoved
            + rowsAdded + rowsRemoved + rowsModified + rowsMoved
            + widgetsAdded + widgetsRemoved + widgetsModified + widgetsMoved
    }

    public var isEmpty: Bool {
        changedItemCount == 0
    }

    /// Deterministic human-readable summary lines suitable for discard and publish confirmations.
    public var summaryLines: [String] {
        var lines: [String] = []
        if !changedBoardSettings.isEmpty {
            let joined = changedBoardSettings.joined(separator: ", ")
            lines.append("Board settings updated: \(joined)")
        }
        let specs: [EntitySummarySpec] = [
            EntitySummarySpec(
                singular: "variable",
                plural: "variables",
                added: variablesAdded,
                removed: variablesRemoved,
                modified: variablesModified,
                moved: variablesMoved
            ),
            EntitySummarySpec(
                singular: "named query",
                plural: "named queries",
                added: namedQueriesAdded,
                removed: namedQueriesRemoved,
                modified: namedQueriesModified,
                moved: 0
            ),
            EntitySummarySpec(
                singular: "named formula",
                plural: "named formulas",
                added: namedFormulasAdded,
                removed: namedFormulasRemoved,
                modified: namedFormulasModified,
                moved: 0
            ),
            EntitySummarySpec(
                singular: "section",
                plural: "sections",
                added: sectionsAdded,
                removed: sectionsRemoved,
                modified: sectionsModified,
                moved: sectionsMoved
            ),
            EntitySummarySpec(
                singular: "row",
                plural: "rows",
                added: rowsAdded,
                removed: rowsRemoved,
                modified: rowsModified,
                moved: rowsMoved
            ),
            EntitySummarySpec(
                singular: "widget",
                plural: "widgets",
                added: widgetsAdded,
                removed: widgetsRemoved,
                modified: widgetsModified,
                moved: widgetsMoved
            ),
        ]
        for spec in specs {
            appendEntityLine(spec, to: &lines)
        }
        return lines
    }

    public init(
        changedBoardSettings: [String] = [],
        variablesAdded: Int = 0,
        variablesRemoved: Int = 0,
        variablesModified: Int = 0,
        variablesMoved: Int = 0,
        namedQueriesAdded: Int = 0,
        namedQueriesRemoved: Int = 0,
        namedQueriesModified: Int = 0,
        namedFormulasAdded: Int = 0,
        namedFormulasRemoved: Int = 0,
        namedFormulasModified: Int = 0,
        sectionsAdded: Int = 0,
        sectionsRemoved: Int = 0,
        sectionsModified: Int = 0,
        sectionsMoved: Int = 0,
        rowsAdded: Int = 0,
        rowsRemoved: Int = 0,
        rowsModified: Int = 0,
        rowsMoved: Int = 0,
        widgetsAdded: Int = 0,
        widgetsRemoved: Int = 0,
        widgetsModified: Int = 0,
        widgetsMoved: Int = 0
    ) {
        self.changedBoardSettings = changedBoardSettings
        self.variablesAdded = variablesAdded
        self.variablesRemoved = variablesRemoved
        self.variablesModified = variablesModified
        self.variablesMoved = variablesMoved
        self.namedQueriesAdded = namedQueriesAdded
        self.namedQueriesRemoved = namedQueriesRemoved
        self.namedQueriesModified = namedQueriesModified
        self.namedFormulasAdded = namedFormulasAdded
        self.namedFormulasRemoved = namedFormulasRemoved
        self.namedFormulasModified = namedFormulasModified
        self.sectionsAdded = sectionsAdded
        self.sectionsRemoved = sectionsRemoved
        self.sectionsModified = sectionsModified
        self.sectionsMoved = sectionsMoved
        self.rowsAdded = rowsAdded
        self.rowsRemoved = rowsRemoved
        self.rowsModified = rowsModified
        self.rowsMoved = rowsMoved
        self.widgetsAdded = widgetsAdded
        self.widgetsRemoved = widgetsRemoved
        self.widgetsModified = widgetsModified
        self.widgetsMoved = widgetsMoved
    }

    private func appendEntityLine(_ spec: EntitySummarySpec, to lines: inout [String]) {
        var parts: [String] = []
        if spec.added > 0 { parts.append("\(spec.added) added") }
        if spec.modified > 0 { parts.append("\(spec.modified) updated") }
        if spec.moved > 0 { parts.append("\(spec.moved) moved") }
        if spec.removed > 0 { parts.append("\(spec.removed) removed") }
        guard !parts.isEmpty else { return }
        let total = spec.added + spec.removed + spec.modified + spec.moved
        let label = total == 1 ? spec.singular.capitalized : spec.plural.capitalized
        lines.append("\(label): \(parts.joined(separator: ", "))")
    }
}
