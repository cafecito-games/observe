// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of a named dashboard query with an ephemeral SwiftUI UUID.
public struct DashboardNamedQueryDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var name: String
    public internal(set) var project: String?
    public internal(set) var source: DashboardQuerySource?
    public internal(set) var metric: String?
    public internal(set) var search: String?
    public internal(set) var levels: [LogLevel]
    public internal(set) var whereFilters: [String: String]
    public internal(set) var groupBy: [String]
    public internal(set) var top: Int?
    public internal(set) var aggregation: MetricAggregation?
    public internal(set) var step: String?
    public internal(set) var range: String?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.namedQuery)
    }

    public init(
        id: UUID = UUID(),
        name: String,
        project: String? = nil,
        source: DashboardQuerySource? = nil,
        metric: String? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil,
        aggregation: MetricAggregation? = nil,
        step: String? = nil,
        range: String? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.name = name
        self.project = project
        self.source = source
        self.metric = metric
        self.search = search
        self.levels = levels
        self.whereFilters = whereFilters
        self.groupBy = groupBy
        self.top = top
        self.aggregation = aggregation
        self.step = step
        self.range = range
        self.rawObject = rawObject ?? [:]
        if rawObject == nil {
            self.rawObject = buildDefaultRawObject()
        }
    }

    private func buildDefaultRawObject() -> [String: JSONValue] {
        var object: [String: JSONValue] = [:]
        Self.setOptionalString("project", project, in: &object)
        Self.setOptionalString("source", source?.rawValue, in: &object)
        Self.setOptionalString("metric", metric, in: &object)
        Self.setOptionalString("q", search, in: &object)
        if !levels.isEmpty { object["levels"] = .array(levels.map { .string($0.rawValue) }) }
        if !whereFilters.isEmpty { object["where"] = .object(whereFilters.mapValues(JSONValue.string)) }
        if !groupBy.isEmpty { object["group_by"] = .array(groupBy.map(JSONValue.string)) }
        if let top { object["top"] = .integer(Int64(top)) }
        Self.setOptionalString("agg", aggregation?.rawValue, in: &object)
        Self.setOptionalString("step", step, in: &object)
        Self.setOptionalString("range", range, in: &object)
        return object
    }

    private static func setOptionalString(
        _ key: String,
        _ value: String?,
        in object: inout [String: JSONValue]
    ) {
        if let value {
            object[key] = .string(value)
        }
    }
}

/// Transactional mutation helper for ``DashboardNamedQueryDraft`` preserving unknown keys.
public struct DashboardNamedQueryMutation: Sendable {
    internal var draft: DashboardNamedQueryDraft

    public var name: String { draft.name }
    public var project: String? { draft.project }
    public var source: DashboardQuerySource? { draft.source }
    public var metric: String? { draft.metric }
    public var search: String? { draft.search }
    public var levels: [LogLevel] { draft.levels }
    public var whereFilters: [String: String] { draft.whereFilters }
    public var groupBy: [String] { draft.groupBy }
    public var top: Int? { draft.top }
    public var aggregation: MetricAggregation? { draft.aggregation }
    public var step: String? { draft.step }
    public var range: String? { draft.range }

    internal init(draft: DashboardNamedQueryDraft) {
        self.draft = draft
    }

    public mutating func setName(_ newName: String) throws {
        let validated = try DashboardEditValidation.requireIdentifier(
            newName,
            entity: .namedQuery(id: draft.id, name: draft.name, field: "name")
        )
        guard validated != draft.name else { return }
        draft.name = validated
    }

    public mutating func setProject(_ value: String?) {
        patchOptionalString(value, keyPath: \.project, key: "project")
    }

    public mutating func setSource(_ value: DashboardQuerySource?) {
        guard value != draft.source else { return }
        draft.source = value
        patchRawEnum(value, key: "source")
    }

    public mutating func setMetric(_ value: String?) {
        patchOptionalString(value, keyPath: \.metric, key: "metric")
    }

    public mutating func setSearch(_ value: String?) {
        patchOptionalString(value, keyPath: \.search, key: "q")
    }

    public mutating func setLevels(_ value: [LogLevel]) {
        guard value != draft.levels else { return }
        draft.levels = value
        if value.isEmpty {
            draft.rawObject.removeValue(forKey: "levels")
        } else {
            draft.rawObject["levels"] = .array(value.map { .string($0.rawValue) })
        }
    }

    public mutating func setWhereFilters(_ value: [String: String]) {
        guard value != draft.whereFilters else { return }
        draft.whereFilters = value
        if value.isEmpty {
            draft.rawObject.removeValue(forKey: "where")
        } else {
            draft.rawObject["where"] = .object(value.mapValues(JSONValue.string))
        }
    }

    public mutating func setGroupBy(_ value: [String]) {
        guard value != draft.groupBy else { return }
        draft.groupBy = value
        if value.isEmpty {
            draft.rawObject.removeValue(forKey: "group_by")
        } else {
            draft.rawObject["group_by"] = .array(value.map(JSONValue.string))
        }
    }

    public mutating func setTop(_ value: Int?) throws {
        if let value, value < 0 {
            throw DashboardEditError.invalidFieldValue(
                entity: .namedQuery(id: draft.id, name: draft.name, field: "top"),
                reason: "must be non-negative (got \(value))."
            )
        }
        guard value != draft.top else { return }
        draft.top = value
        if let value {
            draft.rawObject["top"] = .integer(Int64(value))
        } else {
            draft.rawObject.removeValue(forKey: "top")
        }
    }

    public mutating func setAggregation(_ value: MetricAggregation?) {
        guard value != draft.aggregation else { return }
        draft.aggregation = value
        patchRawEnum(value, key: "agg")
    }

    public mutating func setStep(_ value: String?) {
        patchOptionalString(value, keyPath: \.step, key: "step")
    }

    public mutating func setRange(_ value: String?) {
        patchOptionalString(value, keyPath: \.range, key: "range")
    }

    private mutating func patchOptionalString(
        _ value: String?,
        keyPath: WritableKeyPath<DashboardNamedQueryDraft, String?>,
        key: String
    ) {
        let normalized = DashboardEditValidation.normalizeOptionalString(value)
        guard normalized != draft[keyPath: keyPath] else { return }
        draft[keyPath: keyPath] = normalized
        if let normalized {
            draft.rawObject[key] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: key)
        }
    }

    private mutating func patchRawEnum<EnumType: RawRepresentable>(
        _ value: EnumType?,
        key: String
    ) where EnumType.RawValue == String {
        if let value {
            draft.rawObject[key] = .string(value.rawValue)
        } else {
            draft.rawObject.removeValue(forKey: key)
        }
    }
}

/// Mutable draft of a named dashboard formula entry with an ephemeral SwiftUI UUID.
public struct DashboardNamedFormulaDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var name: String
    public internal(set) var expression: String

    public init(id: UUID = UUID(), name: String, expression: String) {
        self.id = id
        self.name = name
        self.expression = expression
    }
}
