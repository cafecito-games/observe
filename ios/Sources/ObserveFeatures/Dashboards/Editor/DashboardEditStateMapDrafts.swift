// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of one `state_map` entry preserving unrecognized sibling keys.
public struct DashboardStateMappingDraft: Sendable, Hashable {
    public var label: String
    public var tone: DashboardStateTone
    public var value: Double?
    public var min: Double?
    public var max: Double?
    public var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.stateMapping
        )
    }

    /// Default two-state starter mappings seeded when creating or switching into a `state_timeline` widget.
    public static let starterMappings: [DashboardStateMappingDraft] = [
        DashboardStateMappingDraft(label: "Healthy", tone: .healthy, value: 1),
        DashboardStateMappingDraft(label: "Down", tone: .critical, value: 0),
    ]

    public init(
        label: String,
        tone: DashboardStateTone,
        value: Double? = nil,
        min: Double? = nil,
        max: Double? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.label = label
        self.tone = tone
        self.value = value
        self.min = min
        self.max = max
        self.rawObject = rawObject ?? [:]
        if rawObject == nil {
            self.rawObject = compiledRawObject()
        }
    }

    /// Builds the updated JSON object for this mapping while preserving any unknown sibling keys.
    public func compiledRawObject() -> [String: JSONValue] {
        var object = rawObject
        object["label"] = .string(label)
        object["tone"] = .string(tone.rawValue)
        if let value {
            object["value"] = Self.encodeNumericValue(value)
        } else {
            object.removeValue(forKey: "value")
        }
        if let min {
            object["min"] = Self.encodeNumericValue(min)
        } else {
            object.removeValue(forKey: "min")
        }
        if let max {
            object["max"] = Self.encodeNumericValue(max)
        } else {
            object.removeValue(forKey: "max")
        }
        return object
    }

    private static func encodeNumericValue(_ number: Double) -> JSONValue {
        if number.isFinite, number.rounded() == number, let intValue = Int64(exactly: number) {
            return .integer(intValue)
        }
        return .double(number)
    }
}
