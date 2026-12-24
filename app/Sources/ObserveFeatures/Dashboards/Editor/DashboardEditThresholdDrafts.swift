// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of `colour_by` thresholds preserving unrecognized sibling keys.
public struct DashboardColourThresholdsDraft: Sendable, Hashable {
    public internal(set) var warnAbove: Double?
    public internal(set) var criticalAbove: Double?
    public internal(set) var warnBelow: Double?
    public internal(set) var criticalBelow: Double?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.colourThresholds
        )
    }

    public init(
        warnAbove: Double? = nil,
        criticalAbove: Double? = nil,
        warnBelow: Double? = nil,
        criticalBelow: Double? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.warnAbove = warnAbove
        self.criticalAbove = criticalAbove
        self.warnBelow = warnBelow
        self.criticalBelow = criticalBelow
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = [:]
            if let warnAbove { object["warn_above"] = .double(warnAbove) }
            if let criticalAbove { object["critical_above"] = .double(criticalAbove) }
            if let warnBelow { object["warn_below"] = .double(warnBelow) }
            if let criticalBelow { object["critical_below"] = .double(criticalBelow) }
            self.rawObject = object
        }
    }
}

/// Transactional mutation helper for ``DashboardColourThresholdsDraft`` preserving unknown keys.
public struct DashboardColourThresholdsMutation: Sendable {
    internal var draft: DashboardColourThresholdsDraft
    private let widgetID: UUID
    private let rawType: String

    public var warnAbove: Double? { draft.warnAbove }
    public var criticalAbove: Double? { draft.criticalAbove }
    public var warnBelow: Double? { draft.warnBelow }
    public var criticalBelow: Double? { draft.criticalBelow }

    internal init(draft: DashboardColourThresholdsDraft, widgetID: UUID, rawType: String) {
        self.draft = draft
        self.widgetID = widgetID
        self.rawType = rawType
    }

    public mutating func setWarnAbove(_ value: Double?) throws {
        try patchFiniteDouble(value, keyPath: \.warnAbove, key: "warn_above")
    }

    public mutating func setCriticalAbove(_ value: Double?) throws {
        try patchFiniteDouble(value, keyPath: \.criticalAbove, key: "critical_above")
    }

    public mutating func setWarnBelow(_ value: Double?) throws {
        try patchFiniteDouble(value, keyPath: \.warnBelow, key: "warn_below")
    }

    public mutating func setCriticalBelow(_ value: Double?) throws {
        try patchFiniteDouble(value, keyPath: \.criticalBelow, key: "critical_below")
    }

    private mutating func patchFiniteDouble(
        _ value: Double?,
        keyPath: WritableKeyPath<DashboardColourThresholdsDraft, Double?>,
        key: String
    ) throws {
        if let value {
            _ = try DashboardEditValidation.requireFiniteDouble(
                value,
                entity: .widget(id: widgetID, rawType: rawType, field: "colour_by.\(key)"),
                path: "colour_by.\(key)"
            )
        }
        guard value != draft[keyPath: keyPath] else { return }
        draft[keyPath: keyPath] = value
        if let value {
            draft.rawObject[key] = .double(value)
        } else {
            draft.rawObject.removeValue(forKey: key)
        }
    }
}

/// Lossless mutable draft of a chart `threshold` rule preserving unrecognized sibling keys.
public struct DashboardThresholdRuleDraft: Sendable, Hashable {
    public internal(set) var op: DashboardThresholdOperator
    public internal(set) var value: Double
    public internal(set) var label: String?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.thresholdRule
        )
    }

    public init(
        op: DashboardThresholdOperator,
        value: Double,
        label: String? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.op = op
        self.value = value
        self.label = label
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = [
                "op": .string(op.rawValue),
                "value": .double(value),
            ]
            if let label { object["label"] = .string(label) }
            self.rawObject = object
        }
    }
}

/// Transactional mutation helper for ``DashboardThresholdRuleDraft`` preserving unknown keys.
public struct DashboardThresholdRuleMutation: Sendable {
    internal var draft: DashboardThresholdRuleDraft
    private let widgetID: UUID
    private let rawType: String

    public var op: DashboardThresholdOperator { draft.op }
    public var value: Double { draft.value }
    public var label: String? { draft.label }

    internal init(draft: DashboardThresholdRuleDraft, widgetID: UUID, rawType: String) {
        self.draft = draft
        self.widgetID = widgetID
        self.rawType = rawType
    }

    public mutating func setOperator(_ newOp: DashboardThresholdOperator) {
        guard newOp != draft.op else { return }
        draft.op = newOp
        draft.rawObject["op"] = .string(newOp.rawValue)
    }

    public mutating func setValue(_ newValue: Double) throws {
        _ = try DashboardEditValidation.requireFiniteDouble(
            newValue,
            entity: .widget(id: widgetID, rawType: rawType, field: "threshold.value"),
            path: "threshold.value"
        )
        guard newValue != draft.value else { return }
        draft.value = newValue
        draft.rawObject["value"] = .double(newValue)
    }

    public mutating func setLabel(_ newLabel: String?) {
        let normalized = DashboardEditValidation.normalizeOptionalString(newLabel)
        guard normalized != draft.label else { return }
        draft.label = normalized
        if let normalized {
            draft.rawObject["label"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "label")
        }
    }
}
