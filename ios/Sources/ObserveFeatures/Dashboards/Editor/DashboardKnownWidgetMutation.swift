// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Transactional patcher for recognized version-1 ``DashboardWidgetDraft`` fields.
///
/// Every setter updates only its own known key in ``DashboardWidgetDraft/rawObject`` and leaves
/// all unrecognized sibling keys verbatim. Repeated writes with the same value are no-ops.
public struct DashboardKnownWidgetMutation: Sendable {
    internal var draft: DashboardWidgetDraft
    internal var didChangeSpan = false

    public var widget: DashboardWidgetDraft { draft }

    internal init(draft: DashboardWidgetDraft) {
        self.draft = draft
    }

    // MARK: - Header & Query Fields

    public mutating func setTitle(_ value: String?) {
        patchOptionalString(value, keyPath: \.title, key: "title")
    }

    public mutating func setSpan(_ value: Int?) throws {
        if let value, !(1...DashboardDocument.rowColumns).contains(value) {
            throw DashboardEditError.invalidFieldValue(
                entity: entity(field: "span"),
                reason: "must be between 1 and \(DashboardDocument.rowColumns) (got \(value))."
            )
        }
        guard value != draft.span else { return }
        draft.span = value
        didChangeSpan = true
        if let value {
            draft.rawObject["span"] = .integer(Int64(value))
        } else {
            draft.rawObject.removeValue(forKey: "span")
        }
    }

    public mutating func setProject(_ value: String?) {
        patchOptionalString(value, keyPath: \.project, key: "project")
    }

    public mutating func setRange(_ value: String?) {
        patchOptionalString(value, keyPath: \.range, key: "range")
    }

    public mutating func setQuery(_ value: String?) {
        patchOptionalString(value, keyPath: \.query, key: "query")
    }

    public mutating func setFormula(_ value: String?) {
        patchOptionalString(value, keyPath: \.formula, key: "formula")
    }

    public mutating func setSource(_ value: DashboardQuerySource?) {
        guard value != draft.source else { return }
        draft.source = value
        patchEnum(value, key: "source")
    }

    public mutating func setMetric(_ value: String?) {
        patchOptionalString(value, keyPath: \.metric, key: "metric")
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
        try patchOptionalNonNegativeInt(value, keyPath: \.top, key: "top")
    }

    // MARK: - Internal Patch Helpers

    internal func entity(field: String) -> DashboardEditEntityRef {
        .widget(id: draft.id, rawType: draft.rawType, field: field)
    }

    internal mutating func patchOptionalString(
        _ value: String?,
        keyPath: WritableKeyPath<DashboardWidgetDraft, String?>,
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

    internal mutating func patchOptionalNonNegativeInt(
        _ value: Int?,
        keyPath: WritableKeyPath<DashboardWidgetDraft, Int?>,
        key: String
    ) throws {
        if let value, value < 0 {
            throw DashboardEditError.invalidFieldValue(
                entity: entity(field: key),
                reason: "must be non-negative (got \(value))."
            )
        }
        guard value != draft[keyPath: keyPath] else { return }
        draft[keyPath: keyPath] = value
        if let value {
            draft.rawObject[key] = .integer(Int64(value))
        } else {
            draft.rawObject.removeValue(forKey: key)
        }
    }

    internal mutating func patchEnum<EnumType: RawRepresentable>(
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

extension DashboardKnownWidgetMutation {
    // MARK: - Visualization Fields

    public mutating func setAggregation(_ value: MetricAggregation?) {
        guard value != draft.aggregation else { return }
        draft.aggregation = value
        patchEnum(value, key: "agg")
    }

    public mutating func setAggregationOrder(_ value: DashboardAggregationOrder?) {
        guard value != draft.aggregationOrder else { return }
        draft.aggregationOrder = value
        patchEnum(value, key: "agg_order")
    }

    public mutating func setAggregations(_ value: [MetricAggregation]) {
        guard value != draft.aggregations else { return }
        draft.aggregations = value
        if value.isEmpty {
            draft.rawObject.removeValue(forKey: "aggs")
        } else {
            draft.rawObject["aggs"] = .array(value.map { .string($0.rawValue) })
        }
    }

    public mutating func setStep(_ value: String?) {
        patchOptionalString(value, keyPath: \.step, key: "step")
    }

    public mutating func setUnit(_ value: String?) {
        patchOptionalString(value, keyPath: \.unit, key: "unit")
    }

    public mutating func setStackMode(_ value: DashboardStackMode?) {
        guard value != draft.stackMode else { return }
        draft.stackMode = value
        patchEnum(value, key: "stack_mode")
    }

    public mutating func setCompare(_ value: DashboardCompareMode?) {
        guard value != draft.compare else { return }
        draft.compare = value
        patchEnum(value, key: "compare")
    }

    public mutating func setSparkline(_ value: Bool) {
        guard value != draft.sparkline else { return }
        draft.sparkline = value
        if value {
            draft.rawObject["sparkline"] = .bool(true)
        } else {
            draft.rawObject.removeValue(forKey: "sparkline")
        }
    }

    public mutating func setColourBy(_ value: DashboardColourThresholdsDraft?) throws {
        if let value {
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(value.rawObject),
                entity: entity(field: "colour_by"),
                path: "colour_by"
            )
        }
        guard value != draft.colourBy else { return }
        draft.colourBy = value
        if let value {
            draft.rawObject["colour_by"] = .object(value.rawObject)
        } else {
            draft.rawObject.removeValue(forKey: "colour_by")
        }
    }

    public mutating func updateColourBy(
        _ mutate: (inout DashboardColourThresholdsMutation) throws -> Void
    ) throws {
        let starting = draft.colourBy ?? DashboardColourThresholdsDraft()
        var mutation = DashboardColourThresholdsMutation(
            draft: starting,
            widgetID: draft.id,
            rawType: draft.rawType
        )
        try mutate(&mutation)
        try setColourBy(mutation.draft)
    }

    public mutating func setThreshold(_ value: DashboardThresholdRuleDraft?) throws {
        if let value {
            _ = try DashboardEditValidation.requireFiniteDouble(
                value.value,
                entity: entity(field: "threshold.value"),
                path: "threshold.value"
            )
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(value.rawObject),
                entity: entity(field: "threshold"),
                path: "threshold"
            )
        }
        guard value != draft.threshold else { return }
        draft.threshold = value
        if let value {
            draft.rawObject["threshold"] = .object(value.rawObject)
        } else {
            draft.rawObject.removeValue(forKey: "threshold")
        }
    }

    public mutating func updateThreshold(
        defaultOperator: DashboardThresholdOperator = .greaterThan,
        defaultValue: Double = 0,
        _ mutate: (inout DashboardThresholdRuleMutation) throws -> Void
    ) throws {
        let starting =
            draft.threshold
            ?? DashboardThresholdRuleDraft(op: defaultOperator, value: defaultValue)
        var mutation = DashboardThresholdRuleMutation(
            draft: starting,
            widgetID: draft.id,
            rawType: draft.rawType
        )
        try mutate(&mutation)
        try setThreshold(mutation.draft)
    }

    public mutating func setOf(_ value: Double?) throws {
        if let value {
            _ = try DashboardEditValidation.requireFiniteDouble(
                value,
                entity: entity(field: "of"),
                path: "of"
            )
            guard value > 0 else {
                throw DashboardEditError.invalidFieldValue(
                    entity: entity(field: "of"),
                    reason: "must be a positive finite number."
                )
            }
        }
        guard value != draft.of else { return }
        draft.of = value
        if let value {
            draft.rawObject["of"] = .double(value)
        } else {
            draft.rawObject.removeValue(forKey: "of")
        }
    }

    public mutating func setStyle(_ value: DashboardMeterStyle?) {
        guard value != draft.style else { return }
        draft.style = value
        patchEnum(value, key: "style")
    }

    // MARK: - Operational & Telemetry Filters

    public mutating func setRuleset(_ value: String?) {
        patchOptionalString(value, keyPath: \.ruleset, key: "ruleset")
    }

    public mutating func setStates(_ value: [AlertStatus]) {
        guard value != draft.states else { return }
        draft.states = value
        if value.isEmpty {
            draft.rawObject.removeValue(forKey: "states")
        } else {
            draft.rawObject["states"] = .array(value.map { .string($0.rawValue) })
        }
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

    public mutating func setSearch(_ value: String?) {
        patchOptionalString(value, keyPath: \.search, key: "q")
    }

    public mutating func setStatus(_ value: IssueStatus?) {
        guard value != draft.status else { return }
        draft.status = value
        patchEnum(value, key: "status")
    }

    public mutating func setLevel(_ value: EventLevel?) {
        guard value != draft.level else { return }
        draft.level = value
        patchEnum(value, key: "level")
    }

    public mutating func setOrderBy(_ value: DashboardIssueOrderBy?) {
        guard value != draft.orderBy else { return }
        draft.orderBy = value
        patchEnum(value, key: "order_by")
    }

    public mutating func setService(_ value: String?) {
        patchOptionalString(value, keyPath: \.service, key: "service")
    }

    public mutating func setOperation(_ value: String?) {
        patchOptionalString(value, keyPath: \.operation, key: "op")
    }

    public mutating func setName(_ value: String?) {
        patchOptionalString(value, keyPath: \.name, key: "name")
    }

    public mutating func setMinimumDurationMilliseconds(_ value: Double?) throws {
        if let value {
            _ = try DashboardEditValidation.requireFiniteDouble(
                value,
                entity: entity(field: "min_ms"),
                path: "min_ms"
            )
            guard value >= 0 else {
                throw DashboardEditError.invalidFieldValue(
                    entity: entity(field: "min_ms"),
                    reason: "must be a non-negative finite number."
                )
            }
        }
        guard value != draft.minimumDurationMilliseconds else { return }
        draft.minimumDurationMilliseconds = value
        if let value {
            draft.rawObject["min_ms"] = .double(value)
        } else {
            draft.rawObject.removeValue(forKey: "min_ms")
        }
    }

    public mutating func setRelease(_ value: String?) {
        patchOptionalString(value, keyPath: \.release, key: "release")
    }

    public mutating func setEnvironment(_ value: String?) {
        patchOptionalString(value, keyPath: \.environment, key: "env")
    }

    public mutating func setLimit(_ value: Int?) throws {
        try patchOptionalNonNegativeInt(value, keyPath: \.limit, key: "limit")
    }

    public mutating func setMarkdown(_ value: String?) {
        let normalized = (value?.isEmpty == true) ? nil : value
        guard normalized != draft.markdown else { return }
        draft.markdown = normalized
        if let normalized {
            draft.rawObject["markdown"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "markdown")
        }
    }
}
