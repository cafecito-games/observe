// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure, identity-based diff calculator comparing a working ``DashboardDocumentDraft`` against
/// its baseline.
internal enum DashboardEditChangeDiff {
    private struct EntityDelta {
        var added = 0
        var removed = 0
        var modified = 0
        var moved = 0
    }

    private struct IndexedChild<Value> {
        let parentID: UUID
        let value: Value
    }

    static func summarize(
        baseline: DashboardDocumentDraft,
        current: DashboardDocumentDraft,
        baselineCanonicalJSON: Data? = nil,
        currentCanonicalJSON: Data? = nil
    ) -> DashboardEditStructuralSummary {
        let isCanonicalMatch =
            baselineCanonicalJSON != nil
            && currentCanonicalJSON != nil
            && baselineCanonicalJSON == currentCanonicalJSON
        if isCanonicalMatch {
            return .empty
        }

        let boardSettings = diffBoardSettings(baseline: baseline, current: current)
        let variables = diffVariables(baseline: baseline.variables, current: current.variables)
        let queries = diffNamedQueries(baseline: baseline.queries, current: current.queries)
        let formulas = diffNamedFormulas(baseline: baseline.formulas, current: current.formulas)
        let sections = diffSections(baseline: baseline.sections, current: current.sections)
        let rows = diffRows(baseline: baseline.sections, current: current.sections)
        let widgets = diffWidgets(baseline: baseline.sections, current: current.sections)

        return DashboardEditStructuralSummary(
            changedBoardSettings: boardSettings,
            variablesAdded: variables.added,
            variablesRemoved: variables.removed,
            variablesModified: variables.modified,
            variablesMoved: variables.moved,
            namedQueriesAdded: queries.added,
            namedQueriesRemoved: queries.removed,
            namedQueriesModified: queries.modified,
            namedFormulasAdded: formulas.added,
            namedFormulasRemoved: formulas.removed,
            namedFormulasModified: formulas.modified,
            sectionsAdded: sections.added,
            sectionsRemoved: sections.removed,
            sectionsModified: sections.modified,
            sectionsMoved: sections.moved,
            rowsAdded: rows.added,
            rowsRemoved: rows.removed,
            rowsModified: rows.modified,
            rowsMoved: rows.moved,
            widgetsAdded: widgets.added,
            widgetsRemoved: widgets.removed,
            widgetsModified: widgets.modified,
            widgetsMoved: widgets.moved
        )
    }
}

extension DashboardEditChangeDiff {
    private static func diffBoardSettings(
        baseline: DashboardDocumentDraft,
        current: DashboardDocumentDraft
    ) -> [String] {
        var changed: [String] = []
        if baseline.version != current.version { changed.append("version") }
        if baseline.title != current.title { changed.append("title") }
        if baseline.project != current.project { changed.append("project") }
        if baseline.rawObject["range"] != current.rawObject["range"] { changed.append("range") }
        if baseline.rawObject["refresh"] != current.rawObject["refresh"] { changed.append("refresh") }
        if effectiveGlanceValue(for: baseline) != effectiveGlanceValue(for: current) {
            changed.append("glance")
        }

        let allUnknownKeys = Set(baseline.unknownFields.keys).union(current.unknownFields.keys)
        for key in allUnknownKeys.sorted() where baseline.unknownFields[key] != current.unknownFields[key] {
            changed.append(key)
        }
        return changed.sorted()
    }

    private static func effectiveGlanceValue(for draft: DashboardDocumentDraft) -> JSONValue? {
        if let glance = draft.glance { return .object(glance.rawObject) }
        if draft.hasMutatedGlance { return nil }
        return draft.rawObject["glance"]
    }

    private static func diffVariables(
        baseline: [DashboardVariableDraft],
        current: [DashboardVariableDraft]
    ) -> EntityDelta {
        let baseByID = Dictionary(uniqueKeysWithValues: baseline.map { ($0.id, $0) })
        let curByID = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        let movedIDs = displacedIDs(baselineOrder: baseline.map(\.id), currentOrder: current.map(\.id))

        var delta = EntityDelta()
        for variable in current {
            guard let previous = baseByID[variable.id] else {
                delta.added += 1
                continue
            }
            if previous.rawObject != variable.rawObject {
                delta.modified += 1
            } else if movedIDs.contains(variable.id) {
                delta.moved += 1
            }
        }
        for variable in baseline where curByID[variable.id] == nil {
            delta.removed += 1
        }
        return delta
    }

    private static func diffNamedQueries(
        baseline: [DashboardNamedQueryDraft],
        current: [DashboardNamedQueryDraft]
    ) -> EntityDelta {
        let baseByID = Dictionary(uniqueKeysWithValues: baseline.map { ($0.id, $0) })
        let curByID = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        var delta = EntityDelta()
        for query in current {
            guard let previous = baseByID[query.id] else {
                delta.added += 1
                continue
            }
            if previous.name != query.name || previous.rawObject != query.rawObject {
                delta.modified += 1
            }
        }
        for query in baseline where curByID[query.id] == nil {
            delta.removed += 1
        }
        return delta
    }

    private static func diffNamedFormulas(
        baseline: [DashboardNamedFormulaDraft],
        current: [DashboardNamedFormulaDraft]
    ) -> EntityDelta {
        let baseByID = Dictionary(uniqueKeysWithValues: baseline.map { ($0.id, $0) })
        let curByID = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        var delta = EntityDelta()
        for formula in current {
            guard let previous = baseByID[formula.id] else {
                delta.added += 1
                continue
            }
            if previous.name != formula.name || previous.expression != formula.expression {
                delta.modified += 1
            }
        }
        for formula in baseline where curByID[formula.id] == nil {
            delta.removed += 1
        }
        return delta
    }

    private static func diffSections(
        baseline: [DashboardSectionDraft],
        current: [DashboardSectionDraft]
    ) -> EntityDelta {
        let baseByID = Dictionary(uniqueKeysWithValues: baseline.map { ($0.id, $0) })
        let curByID = Dictionary(uniqueKeysWithValues: current.map { ($0.id, $0) })
        let movedIDs = displacedIDs(baselineOrder: baseline.map(\.id), currentOrder: current.map(\.id))

        var delta = EntityDelta()
        for section in current {
            guard let previous = baseByID[section.id] else {
                delta.added += 1
                continue
            }
            if ownSectionObject(previous) != ownSectionObject(section) {
                delta.modified += 1
            } else if movedIDs.contains(section.id) {
                delta.moved += 1
            }
        }
        for section in baseline where curByID[section.id] == nil {
            delta.removed += 1
        }
        return delta
    }

    private static func diffRows(
        baseline: [DashboardSectionDraft],
        current: [DashboardSectionDraft]
    ) -> EntityDelta {
        let baseIndex = indexRows(in: baseline)
        let curIndex = indexRows(in: current)
        return diffHierarchicalChildren(
            baselineItems: baseIndex.items,
            baselineOrders: baseIndex.orders,
            currentItems: curIndex.items,
            currentOrders: curIndex.orders,
            isEqual: { ownRowObject($0) == ownRowObject($1) }
        )
    }

    private static func diffWidgets(
        baseline: [DashboardSectionDraft],
        current: [DashboardSectionDraft]
    ) -> EntityDelta {
        let baseIndex = indexWidgets(in: baseline)
        let curIndex = indexWidgets(in: current)
        return diffHierarchicalChildren(
            baselineItems: baseIndex.items,
            baselineOrders: baseIndex.orders,
            currentItems: curIndex.items,
            currentOrders: curIndex.orders,
            isEqual: { widgetComparableObject($0) == widgetComparableObject($1) }
        )
    }

    private static func indexRows(
        in sections: [DashboardSectionDraft]
    ) -> (items: [UUID: IndexedChild<DashboardRowDraft>], orders: [UUID: [UUID]]) {
        var items: [UUID: IndexedChild<DashboardRowDraft>] = [:]
        var orders: [UUID: [UUID]] = [:]
        for section in sections {
            orders[section.id] = section.rows.map(\.id)
            for row in section.rows {
                items[row.id] = IndexedChild(parentID: section.id, value: row)
            }
        }
        return (items, orders)
    }

    private static func indexWidgets(
        in sections: [DashboardSectionDraft]
    ) -> (items: [UUID: IndexedChild<DashboardWidgetDraft>], orders: [UUID: [UUID]]) {
        var items: [UUID: IndexedChild<DashboardWidgetDraft>] = [:]
        var orders: [UUID: [UUID]] = [:]
        for section in sections {
            for row in section.rows {
                orders[row.id] = row.widgets.map(\.id)
                for widget in row.widgets {
                    items[widget.id] = IndexedChild(parentID: row.id, value: widget)
                }
            }
        }
        return (items, orders)
    }

    private static func diffHierarchicalChildren<Value>(
        baselineItems: [UUID: IndexedChild<Value>],
        baselineOrders: [UUID: [UUID]],
        currentItems: [UUID: IndexedChild<Value>],
        currentOrders: [UUID: [UUID]],
        isEqual: (Value, Value) -> Bool
    ) -> EntityDelta {
        var displacedInSameParent: Set<UUID> = []
        for (parentID, currentOrder) in currentOrders {
            guard let baseOrder = baselineOrders[parentID] else { continue }
            displacedInSameParent.formUnion(
                displacedIDs(baselineOrder: baseOrder, currentOrder: currentOrder)
            )
        }

        var delta = EntityDelta()
        for (itemID, currentEntry) in currentItems {
            guard let previousEntry = baselineItems[itemID] else {
                delta.added += 1
                continue
            }
            if !isEqual(previousEntry.value, currentEntry.value) {
                delta.modified += 1
            } else if previousEntry.parentID != currentEntry.parentID || displacedInSameParent.contains(itemID) {
                delta.moved += 1
            }
        }
        for itemID in baselineItems.keys where currentItems[itemID] == nil {
            delta.removed += 1
        }
        return delta
    }

    private static func ownSectionObject(_ section: DashboardSectionDraft) -> [String: JSONValue] {
        var object = section.rawObject
        object["id"] = .string(section.sectionID)
        DashboardCanonicalCompiler.setTrimmedPreservingRaw(
            "title",
            semanticValue: section.title,
            in: &object
        )
        object.removeValue(forKey: "rows")
        return object
    }

    private static func ownRowObject(_ row: DashboardRowDraft) -> [String: JSONValue] {
        var object = row.rawObject
        DashboardCanonicalCompiler.setTrimmedPreservingRaw(
            "height",
            semanticValue: row.height.rawValue,
            in: &object
        )
        object.removeValue(forKey: "widgets")
        return object
    }

    private static func widgetComparableObject(_ widget: DashboardWidgetDraft) -> [String: JSONValue] {
        if widget.isUnsupported { return widget.rawObject }
        var object = widget.rawObject
        DashboardCanonicalCompiler.setTrimmedPreservingRaw(
            "type",
            semanticValue: widget.rawType,
            in: &object
        )
        if let colourBy = widget.colourBy { object["colour_by"] = .object(colourBy.rawObject) }
        if let threshold = widget.threshold { object["threshold"] = .object(threshold.rawObject) }
        if !widget.stateMap.isEmpty {
            object["state_map"] = .array(widget.stateMap.map { .object($0.compiledRawObject()) })
        }
        if !widget.annotations.isEmpty {
            object["annotations"] = .array(widget.annotations.map { .object($0.rawObject) })
        } else {
            object.removeValue(forKey: "annotations")
        }
        if !widget.steps.isEmpty {
            object["steps"] = .array(widget.steps.map { .object($0.compiledRawObject()) })
        }
        return object
    }

    private static func displacedIDs(baselineOrder: [UUID], currentOrder: [UUID]) -> Set<UUID> {
        let currentSet = Set(currentOrder)
        let baselineSet = Set(baselineOrder)
        let survivingBaseline = baselineOrder.filter { currentSet.contains($0) }
        let survivingCurrent = currentOrder.filter { baselineSet.contains($0) }
        guard survivingBaseline.count == survivingCurrent.count, !survivingBaseline.isEmpty else {
            return []
        }
        if survivingBaseline == survivingCurrent { return [] }
        let table = buildLCSTable(lhs: survivingBaseline, rhs: survivingCurrent)
        let lcsIDs = extractLCSIDs(lhs: survivingBaseline, rhs: survivingCurrent, table: table)
        return Set(survivingCurrent).subtracting(lcsIDs)
    }

    private static func buildLCSTable(lhs: [UUID], rhs: [UUID]) -> [[Int]] {
        var table = Array(repeating: Array(repeating: 0, count: rhs.count + 1), count: lhs.count + 1)
        for row in stride(from: lhs.count - 1, through: 0, by: -1) {
            for col in stride(from: rhs.count - 1, through: 0, by: -1) {
                if lhs[row] == rhs[col] {
                    table[row][col] = table[row + 1][col + 1] + 1
                } else {
                    table[row][col] = max(table[row + 1][col], table[row][col + 1])
                }
            }
        }
        return table
    }

    private static func extractLCSIDs(lhs: [UUID], rhs: [UUID], table: [[Int]]) -> Set<UUID> {
        var lcsIDs: Set<UUID> = []
        var row = 0
        var col = 0
        while row < lhs.count, col < rhs.count {
            if lhs[row] == rhs[col] {
                lcsIDs.insert(lhs[row])
                row += 1
                col += 1
            } else if table[row + 1][col] >= table[row][col + 1] {
                row += 1
            } else {
                col += 1
            }
        }
        return lcsIDs
    }
}
