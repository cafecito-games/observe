// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of one ordered stage inside a `funnel` widget preserving unknown sibling keys.
public struct DashboardFunnelStepDraft: Sendable, Hashable, Identifiable {
    /// Ephemeral SwiftUI list identity (never serialized to JSON or YAML).
    public let id: UUID
    public var stepID: String?
    public var label: String
    public var query: String?
    public var formula: String?
    public var aggregation: MetricAggregation?
    public var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.funnelStep
        )
    }

    public init(
        id: UUID = UUID(),
        stepID: String? = nil,
        label: String,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.stepID = stepID
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.rawObject = rawObject ?? [:]
        if rawObject == nil {
            self.rawObject = compiledRawObject()
        }
    }

    /// Returns a duplicate with a fresh ephemeral SwiftUI identifier preserving all wire fields.
    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardFunnelStepDraft {
        DashboardFunnelStepDraft(
            id: newID,
            stepID: stepID,
            label: label,
            query: query,
            formula: formula,
            aggregation: aggregation,
            rawObject: compiledRawObject()
        )
    }

    /// Builds the updated JSON object for this stage while preserving any unknown sibling keys.
    public func compiledRawObject() -> [String: JSONValue] {
        var object = rawObject
        let normalizedID = DashboardEditValidation.normalizeOptionalString(stepID)
        if let normalizedID {
            object["id"] = .string(normalizedID)
        } else {
            object.removeValue(forKey: "id")
        }
        object["label"] = .string(label)
        let normalizedQuery = DashboardEditValidation.normalizeOptionalString(query)
        if let normalizedQuery {
            object["query"] = .string(normalizedQuery)
        } else {
            object.removeValue(forKey: "query")
        }
        let normalizedFormula = DashboardEditValidation.normalizeOptionalString(formula)
        if let normalizedFormula {
            object["formula"] = .string(normalizedFormula)
        } else {
            object.removeValue(forKey: "formula")
        }
        if let aggregation {
            object["agg"] = .string(aggregation.rawValue)
        } else {
            object.removeValue(forKey: "agg")
        }
        return object
    }
}
