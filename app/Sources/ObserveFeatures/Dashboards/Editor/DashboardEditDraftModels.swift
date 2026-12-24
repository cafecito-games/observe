// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Known wire JSON key sets mirroring `ObserveKit.DashboardDecoder` so unknown sibling keys
/// can be inspected and preserved verbatim at every nesting level.
internal enum DashboardEditKnownKeys {
    static let document: Set<String> = [
        "version", "dashboard", "title", "project", "range", "refresh",
        "variables", "glance", "queries", "formulas", "sections",
    ]
    static let variable: Set<String> = ["name", "from", "values", "default"]
    static let glance: Set<String> = ["sections", "dim_after", "alert_takeover"]
    static let namedQuery: Set<String> = [
        "project", "source", "metric", "q", "levels", "where",
        "group_by", "top", "agg", "step", "range",
    ]
    static let section: Set<String> = ["id", "title", "collapsed", "rows"]
    static let row: Set<String> = ["height", "widgets"]
    static let colourThresholds: Set<String> = [
        "warn_above", "critical_above", "warn_below", "critical_below",
    ]
    static let thresholdRule: Set<String> = ["op", "value", "label"]
    static let diagramBinding: Set<String> = [
        "target", "label", "query", "formula", "agg", "agg_order", "unit",
        "warn_above", "critical_above", "warn_below", "critical_below",
    ]
    static let stateMapping: Set<String> = ["label", "tone", "value", "min", "max"]
    static let tableColumn: Set<String> = [
        "id", "label", "query", "formula", "agg", "agg_order", "unit", "sparkline", "colour_by",
    ]
    static let tableSort: Set<String> = ["column", "direction"]
    static let widgetAnnotation: Set<String> = ["query", "kind", "label", "label_field", "limit"]
    static let funnelStep: Set<String> = ["id", "label", "query", "formula", "agg"]
    static let unsupportedWidgetHeader: Set<String> = ["type", "title", "span"]
    static let widget: Set<String> = [
        "type", "title", "span", "project", "range",
        "query", "formula", "source", "metric", "where", "group_by", "top", "heatmap_mode",
        "time_zone", "week_start", "colour_scale",
        "agg", "agg_order", "aggs", "step", "unit", "stack_mode", "histogram_mode",
        "compare", "compare_offset", "compare_display", "trend_polarity", "target", "sparkline",
        "colour_by", "threshold", "annotations", "of", "style", "pie_style", "show_total", "pie_labels",
        "treemap_labels", "treemap_colour",
        "orientation", "bar_mode", "category_by", "series_by", "state_map", "steps", "funnel_layout",
        "freshness", "status_sort", "tile_values", "map_scope", "region_dimension",
        "x_query", "y_query", "x_label", "y_label", "x_unit", "y_unit", "max_points",
        "ruleset", "states", "levels", "q", "status", "level", "order_by",
        "service", "op", "name", "min_ms", "release", "env", "limit",
        "columns", "sort", "markdown", "mermaid", "bindings",
    ]

    static func extractUnknown(
        from object: [String: JSONValue],
        knownKeys: Set<String>
    ) -> [String: JSONValue] {
        var extra: [String: JSONValue] = [:]
        for (key, value) in object where !knownKeys.contains(key) {
            extra[key] = value
        }
        return extra
    }
}

/// Lossless mutable draft of a declarative dashboard document.
public struct DashboardDocumentDraft: Sendable, Hashable {
    public let version: Int
    /// Immutable dashboard storage identifier (`dashboard`).
    public let dashboard: String
    public internal(set) var title: String
    public internal(set) var project: String?
    /// Explicit wire `range` value, or `nil` when omitted in the raw document.
    public internal(set) var range: String?
    /// Explicit wire `refresh` value, or `nil` when omitted in the raw document.
    public internal(set) var refresh: String?
    public internal(set) var variables: [DashboardVariableDraft]
    public internal(set) var glance: DashboardGlanceDraft?
    public internal(set) var queries: [DashboardNamedQueryDraft]
    public internal(set) var formulas: [DashboardNamedFormulaDraft]
    public internal(set) var sections: [DashboardSectionDraft]
    /// Complete backing JSON object for the document root, including untouched unknown keys.
    public internal(set) var rawObject: [String: JSONValue]

    internal var hasMutatedVariables: Bool
    internal var hasMutatedGlance: Bool
    internal var hasMutatedQueries: Bool
    internal var hasMutatedFormulas: Bool

    public var effectiveRange: String {
        range ?? DashboardDocument.defaultRange
    }

    public var effectiveRefresh: String {
        refresh ?? DashboardDocument.defaultRefresh
    }

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.document)
    }

    public var widgetCount: Int {
        sections.reduce(0) { sectionTotal, section in
            sectionTotal + section.rows.reduce(0) { $0 + $1.widgets.count }
        }
    }

    public init(
        version: Int = DashboardDocument.latestVersion,
        dashboard: String,
        title: String,
        project: String? = nil,
        range: String? = nil,
        refresh: String? = nil,
        variables: [DashboardVariableDraft] = [],
        glance: DashboardGlanceDraft? = nil,
        queries: [DashboardNamedQueryDraft] = [],
        formulas: [DashboardNamedFormulaDraft] = [],
        sections: [DashboardSectionDraft],
        rawObject: [String: JSONValue]? = nil,
        hasMutatedVariables: Bool = false,
        hasMutatedGlance: Bool = false,
        hasMutatedQueries: Bool = false,
        hasMutatedFormulas: Bool = false
    ) {
        self.version = version
        self.dashboard = dashboard
        self.title = title
        self.project = project
        self.range = range
        self.refresh = refresh
        self.variables = variables
        self.glance = glance
        self.queries = queries
        self.formulas = formulas
        self.sections = sections
        self.hasMutatedVariables = hasMutatedVariables
        self.hasMutatedGlance = hasMutatedGlance
        self.hasMutatedQueries = hasMutatedQueries
        self.hasMutatedFormulas = hasMutatedFormulas
        self.rawObject = rawObject ?? [:]
        if rawObject == nil {
            self.rawObject = buildDefaultRawObject()
        }
    }

    private func buildDefaultRawObject() -> [String: JSONValue] {
        var object: [String: JSONValue] = [
            "version": .integer(Int64(version)),
            "dashboard": .string(dashboard),
            "title": .string(title),
        ]
        if let project { object["project"] = .string(project) }
        if let range { object["range"] = .string(range) }
        if let refresh { object["refresh"] = .string(refresh) }
        return object
    }
}

/// Lossless mutable draft of a board-scoped template variable with an ephemeral SwiftUI UUID.
public struct DashboardVariableDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var name: String
    public internal(set) var from: DashboardVariableSource?
    public internal(set) var values: [String]
    public internal(set) var defaultValue: String?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.variable)
    }

    public init(
        id: UUID = UUID(),
        name: String,
        from: DashboardVariableSource? = nil,
        values: [String] = [],
        defaultValue: String? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.name = name
        self.from = from
        self.values = values
        self.defaultValue = defaultValue
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = ["name": .string(name)]
            if let from { object["from"] = .string(from.rawValue) }
            if !values.isEmpty { object["values"] = .array(values.map(JSONValue.string)) }
            if let defaultValue { object["default"] = .string(defaultValue) }
            self.rawObject = object
        }
    }
}

/// Transactional mutation helper for ``DashboardVariableDraft`` preserving unknown keys.
public struct DashboardVariableMutation: Sendable {
    internal var draft: DashboardVariableDraft

    public var name: String { draft.name }
    public var from: DashboardVariableSource? { draft.from }
    public var values: [String] { draft.values }
    public var defaultValue: String? { draft.defaultValue }

    internal init(draft: DashboardVariableDraft) {
        self.draft = draft
    }

    public mutating func setName(_ newName: String) throws {
        let validated = try DashboardEditValidation.requireIdentifier(
            newName,
            entity: .variable(id: draft.id, name: draft.name, field: "name")
        )
        guard validated != draft.name else { return }
        draft.name = validated
        draft.rawObject["name"] = .string(validated)
    }

    public mutating func setFrom(_ newFrom: DashboardVariableSource?) {
        guard newFrom != draft.from else { return }
        draft.from = newFrom
        if let newFrom {
            draft.rawObject["from"] = .string(newFrom.rawValue)
        } else {
            draft.rawObject.removeValue(forKey: "from")
        }
    }

    public mutating func setValues(_ newValues: [String]) {
        guard newValues != draft.values else { return }
        draft.values = newValues
        if newValues.isEmpty {
            draft.rawObject.removeValue(forKey: "values")
        } else {
            draft.rawObject["values"] = .array(newValues.map(JSONValue.string))
        }
    }

    public mutating func setDefaultValue(_ newDefault: String?) {
        let normalized = DashboardEditValidation.normalizeOptionalString(newDefault)
        guard normalized != draft.defaultValue else { return }
        draft.defaultValue = normalized
        if let normalized {
            draft.rawObject["default"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "default")
        }
    }
}

/// Lossless mutable draft of a dashboard's `glance` configuration.
public struct DashboardGlanceDraft: Sendable, Hashable {
    public internal(set) var sections: [String]
    public internal(set) var dimAfter: String?
    public internal(set) var alertTakeover: DashboardAlertTakeoverLevel?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(from: rawObject, knownKeys: DashboardEditKnownKeys.glance)
    }

    public init(
        sections: [String] = [],
        dimAfter: String? = nil,
        alertTakeover: DashboardAlertTakeoverLevel? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.sections = sections
        self.dimAfter = dimAfter
        self.alertTakeover = alertTakeover
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = [:]
            if !sections.isEmpty { object["sections"] = .array(sections.map(JSONValue.string)) }
            if let dimAfter { object["dim_after"] = .string(dimAfter) }
            if let alertTakeover { object["alert_takeover"] = .string(alertTakeover.rawValue) }
            self.rawObject = object
        }
    }
}

/// Transactional mutation helper for ``DashboardGlanceDraft`` preserving unknown keys.
public struct DashboardGlanceMutation: Sendable {
    internal var draft: DashboardGlanceDraft

    public var sections: [String] { draft.sections }
    public var dimAfter: String? { draft.dimAfter }
    public var alertTakeover: DashboardAlertTakeoverLevel? { draft.alertTakeover }

    internal init(draft: DashboardGlanceDraft) {
        self.draft = draft
    }

    public mutating func setSections(_ newSections: [String]) {
        guard newSections != draft.sections else { return }
        draft.sections = newSections
        if newSections.isEmpty {
            draft.rawObject.removeValue(forKey: "sections")
        } else {
            draft.rawObject["sections"] = .array(newSections.map(JSONValue.string))
        }
    }

    public mutating func setDimAfter(_ newDimAfter: String?) {
        let normalized = DashboardEditValidation.normalizeOptionalString(newDimAfter)
        guard normalized != draft.dimAfter else { return }
        draft.dimAfter = normalized
        if let normalized {
            draft.rawObject["dim_after"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "dim_after")
        }
    }

    public mutating func setAlertTakeover(_ newLevel: DashboardAlertTakeoverLevel?) {
        guard newLevel != draft.alertTakeover else { return }
        draft.alertTakeover = newLevel
        if let newLevel {
            draft.rawObject["alert_takeover"] = .string(newLevel.rawValue)
        } else {
            draft.rawObject.removeValue(forKey: "alert_takeover")
        }
    }
}
