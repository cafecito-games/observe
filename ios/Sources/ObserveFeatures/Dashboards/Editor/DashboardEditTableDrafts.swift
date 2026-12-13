// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of one ordered column inside a `table` widget.
public struct DashboardTableColumnDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var columnID: String
    public internal(set) var label: String?
    public internal(set) var query: String?
    public internal(set) var formula: String?
    public internal(set) var aggregation: MetricAggregation?
    public internal(set) var aggregationOrder: DashboardAggregationOrder?
    public internal(set) var unit: String?
    public internal(set) var sparkline: Bool
    public internal(set) var colourBy: DashboardColourThresholdsDraft?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.tableColumn
        )
    }

    public init(
        id: UUID = UUID(),
        columnID: String,
        label: String? = nil,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        unit: String? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholdsDraft? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.columnID = columnID
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.aggregationOrder = aggregationOrder
        self.unit = unit
        self.sparkline = sparkline
        self.colourBy = colourBy
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = ["id": .string(columnID)]
            if let label { object["label"] = .string(label) }
            if let query { object["query"] = .string(query) }
            if let formula { object["formula"] = .string(formula) }
            if let aggregation { object["agg"] = .string(aggregation.rawValue) }
            if let aggregationOrder { object["agg_order"] = .string(aggregationOrder.rawValue) }
            if let unit { object["unit"] = .string(unit) }
            if sparkline { object["sparkline"] = .bool(true) }
            if let colourBy { object["colour_by"] = .object(colourBy.rawObject) }
            self.rawObject = object
        }
    }

    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardTableColumnDraft {
        DashboardTableColumnDraft(
            id: newID,
            columnID: columnID,
            label: label,
            query: query,
            formula: formula,
            aggregation: aggregation,
            aggregationOrder: aggregationOrder,
            unit: unit,
            sparkline: sparkline,
            colourBy: colourBy,
            rawObject: rawObject
        )
    }

    internal func compiledJSONObject() -> [String: JSONValue] {
        var object = rawObject
        object["id"] = .string(columnID)
        Self.patchOptionalString("label", label, in: &object)
        Self.patchOptionalString("query", query, in: &object)
        Self.patchOptionalString("formula", formula, in: &object)
        Self.patchOptionalString("agg", aggregation?.rawValue, in: &object)
        Self.patchOptionalString("agg_order", aggregationOrder?.rawValue, in: &object)
        Self.patchOptionalString("unit", unit, in: &object)
        if sparkline {
            object["sparkline"] = .bool(true)
        } else {
            object.removeValue(forKey: "sparkline")
        }
        if let colourBy {
            object["colour_by"] = .object(colourBy.rawObject)
        } else {
            object.removeValue(forKey: "colour_by")
        }
        return object
    }

    private static func patchOptionalString(
        _ key: String,
        _ value: String?,
        in object: inout [String: JSONValue]
    ) {
        if let value, !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            object[key] = .string(value)
        } else {
            object.removeValue(forKey: key)
        }
    }
}

/// Lossless mutable draft of `sort` configuration for a `table` widget.
public struct DashboardTableSortDraft: Sendable, Hashable {
    public internal(set) var column: String
    public internal(set) var direction: DashboardTableSortDirection?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.tableSort
        )
    }

    public init(
        column: String,
        direction: DashboardTableSortDirection? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.column = column
        self.direction = direction
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = ["column": .string(column)]
            if let direction {
                object["direction"] = .string(direction.rawValue)
            }
            self.rawObject = object
        }
    }

    internal func compiledJSONObject() -> [String: JSONValue] {
        var object = rawObject
        object["column"] = .string(column)
        if let direction {
            object["direction"] = .string(direction.rawValue)
        } else {
            object.removeValue(forKey: "direction")
        }
        return object
    }
}

extension DashboardKnownWidgetMutation {
    public mutating func setColumns(_ value: [DashboardTableColumnDraft]) throws {
        for (index, column) in value.enumerated() {
            let compiled = column.compiledJSONObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(compiled),
                entity: entity(field: "columns[\(index)]"),
                path: "columns[\(index)]"
            )
        }
        let normalized = value.map { column -> DashboardTableColumnDraft in
            var copy = column
            copy.rawObject = column.compiledJSONObject()
            return copy
        }
        guard normalized != draft.columns else { return }
        draft.columns = normalized
        if normalized.isEmpty {
            draft.rawObject.removeValue(forKey: "columns")
        } else {
            draft.rawObject["columns"] = .array(normalized.map { .object($0.rawObject) })
        }
    }

    public mutating func setSort(_ value: DashboardTableSortDraft?) throws {
        if let value {
            let compiled = value.compiledJSONObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(compiled),
                entity: entity(field: "sort"),
                path: "sort"
            )
            var normalized = value
            normalized.rawObject = compiled
            guard normalized != draft.sort else { return }
            draft.sort = normalized
            draft.rawObject["sort"] = .object(compiled)
        } else {
            guard draft.sort != nil else { return }
            draft.sort = nil
            draft.rawObject.removeValue(forKey: "sort")
        }
    }
}
