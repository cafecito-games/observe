// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of one telemetry binding inside a Mermaid `diagram` widget.
public struct DashboardDiagramBindingDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public var target: String
    public var label: String?
    public var query: String?
    public var formula: String?
    public var aggregation: MetricAggregation?
    public var aggregationOrder: DashboardAggregationOrder?
    public var unit: String?
    public var warnAbove: Double?
    public var criticalAbove: Double?
    public var warnBelow: Double?
    public var criticalBelow: Double?
    public var rawObject: [String: JSONValue]

    public var effectiveAggregationOrder: DashboardAggregationOrder {
        aggregationOrder ?? .before
    }

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.diagramBinding
        )
    }

    public init(
        id: UUID = UUID(),
        target: String,
        label: String? = nil,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        unit: String? = nil,
        warnAbove: Double? = nil,
        criticalAbove: Double? = nil,
        warnBelow: Double? = nil,
        criticalBelow: Double? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.target = target
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.aggregationOrder = aggregationOrder
        self.unit = unit
        self.warnAbove = warnAbove
        self.criticalAbove = criticalAbove
        self.warnBelow = warnBelow
        self.criticalBelow = criticalBelow
        self.rawObject = rawObject ?? [:]
        if rawObject == nil {
            self.rawObject = synchronizedRawObject()
        }
    }

    /// Rebuilds the backing JSON object while preserving any unrecognized sibling keys.
    public func synchronizedRawObject() -> [String: JSONValue] {
        var object = unknownFields
        object["target"] = .string(target)
        if let label, !label.isEmpty { object["label"] = .string(label) }
        if let query, !query.isEmpty { object["query"] = .string(query) }
        if let formula, !formula.isEmpty { object["formula"] = .string(formula) }
        if let aggregation { object["agg"] = .string(aggregation.rawValue) }
        if let aggregationOrder { object["agg_order"] = .string(aggregationOrder.rawValue) }
        if let unit, !unit.isEmpty { object["unit"] = .string(unit) }
        if let warnAbove { object["warn_above"] = .double(warnAbove) }
        if let criticalAbove { object["critical_above"] = .double(criticalAbove) }
        if let warnBelow { object["warn_below"] = .double(warnBelow) }
        if let criticalBelow { object["critical_below"] = .double(criticalBelow) }
        return object
    }

    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardDiagramBindingDraft {
        DashboardDiagramBindingDraft(
            id: newID,
            target: target,
            label: label,
            query: query,
            formula: formula,
            aggregation: aggregation,
            aggregationOrder: aggregationOrder,
            unit: unit,
            warnAbove: warnAbove,
            criticalAbove: criticalAbove,
            warnBelow: warnBelow,
            criticalBelow: criticalBelow,
            rawObject: rawObject
        )
    }
}

/// Pure source-mode state transitions for diagram binding rows so inline formula authoring remains
/// reachable even when a dashboard declares zero named formulas and when clearing the text field.
public enum DashboardDiagramBindingModeEditor: Sendable {
    /// Reports whether `binding` is currently editing a formula (including an empty draft string).
    public static func isFormulaMode(_ binding: DashboardDiagramBindingDraft) -> Bool {
        binding.formula != nil
    }

    /// Switches `binding` between Query mode and Formula mode deterministically.
    public static func switchSourceMode(
        _ binding: inout DashboardDiagramBindingDraft,
        toFormula useFormula: Bool,
        availableFormulas: [String],
        availableQueries: [String]
    ) {
        if useFormula {
            binding.query = nil
            if binding.formula == nil {
                binding.formula = availableFormulas.first ?? ""
            }
        } else {
            binding.formula = nil
            binding.aggregationOrder = nil
            if binding.query?.isEmpty ?? true {
                binding.query = availableQueries.first
            }
        }
    }
}
