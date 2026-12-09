// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Provenance of a dashboard entry in the client catalog.
public enum DashboardSource: String, Sendable, Hashable, CaseIterable, Codable {
    case builtIn = "built_in"
    case local
    case published
}

/// Dynamic discovery source for a dashboard template variable.
public enum DashboardVariableSource: String, Sendable, Hashable, CaseIterable, Codable {
    case dimension
}

/// Minimum alert severity that triggers a chromeless glance-mode alert takeover,
/// ordered `.none < .info < .warning < .critical`.
public enum DashboardAlertTakeoverLevel: String, Sendable, Hashable, CaseIterable, Comparable, Codable {
    case none
    case info
    case warning
    case critical

    private var sortOrder: Int {
        switch self {
        case .none:
            return 0
        case .info:
            return 1
        case .warning:
            return 2
        case .critical:
            return 3
        }
    }

    public static func < (lhs: DashboardAlertTakeoverLevel, rhs: DashboardAlertTakeoverLevel) -> Bool {
        lhs.sortOrder < rhs.sortOrder
    }
}

/// Telemetry source referenced by a named or inline dashboard query.
public enum DashboardQuerySource: String, Sendable, Hashable, CaseIterable, Codable {
    case metrics
    case logs
}

/// Named layout height for a dashboard row.
public enum DashboardRowHeight: String, Sendable, Hashable, CaseIterable, Codable {
    case compact
    case medium
    case tall
}

/// Summary metadata for a server-stored dashboard returned by `GET /v1/dashboards`.
public struct DashboardSummary: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let title: String
    public let project: String?
    public let revision: Int64
    public let updatedAt: Date
    public let updatedBy: String
    public let widgetCount: Int

    public init(
        name: String,
        title: String,
        project: String? = nil,
        revision: Int64,
        updatedAt: Date,
        updatedBy: String,
        widgetCount: Int
    ) {
        self.name = name
        self.title = title
        self.project = project
        self.revision = revision
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
        self.widgetCount = widgetCount
    }
}

/// Stored dashboard record returned by `GET /v1/dashboards/{name}` pairing server revision
/// metadata with the lossless decoded ``DashboardDocument`` and canonical raw JSON bytes.
public struct DashboardRecord: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let revision: Int64
    public let createdAt: Date
    public let updatedAt: Date
    public let updatedBy: String
    public let document: DashboardDocument
    /// Unrecognized top-level keys retained verbatim from the record envelope.
    public let unknownFields: [String: JSONValue]
    /// Complete canonical JSON bytes for this stored record response.
    public let rawJSON: Data

    /// Complete canonical JSON bytes for the embedded dashboard document.
    public var rawDocumentJSON: Data {
        document.rawJSON
    }

    public init(
        name: String,
        revision: Int64,
        createdAt: Date,
        updatedAt: Date,
        updatedBy: String,
        document: DashboardDocument,
        unknownFields: [String: JSONValue] = [:],
        rawJSON: Data? = nil
    ) {
        self.name = name
        self.revision = revision
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.updatedBy = updatedBy
        self.document = document
        self.unknownFields = unknownFields
        if let rawJSON {
            self.rawJSON = rawJSON
        } else {
            self.rawJSON = DashboardCanonicalJSON.encodeRecordFallback(
                DashboardCanonicalJSON.RecordInput(
                    name: name,
                    revision: revision,
                    createdAt: createdAt,
                    updatedAt: updatedAt,
                    updatedBy: updatedBy,
                    document: document,
                    unknownFields: unknownFields
                )
            )
        }
    }
}

/// Declarative dashboard document pairing typed version-1 rendering fields with lossless
/// canonical JSON bytes and preserved unknown keys.
public struct DashboardDocument: Sendable, Hashable, Identifiable {
    /// Current schema version supported by the version-1 typed projection.
    public static let latestVersion = 1
    /// Default query time window applied when `range` is omitted.
    public static let defaultRange = "1h"
    /// Default auto-refresh interval applied when `refresh` is omitted.
    public static let defaultRefresh = "30s"
    /// Fixed number of layout columns in every dashboard row.
    public static let rowColumns = 12

    public var id: String {
        dashboard
    }

    public let version: Int
    public let dashboard: String
    public let title: String
    public let project: String?
    public let range: String
    public let refresh: String
    public let variables: [DashboardVariable]
    public let glance: DashboardGlanceConfig?
    public let queries: [String: DashboardNamedQuery]
    public let formulas: [String: String]
    public let sections: [DashboardSection]
    /// Unrecognized top-level keys retained verbatim from the document object.
    public let unknownFields: [String: JSONValue]
    /// Complete canonical JSON bytes of the document without dropping unknown keys or widgets.
    public let rawJSON: Data

    /// Total number of widgets across every section and row in this document.
    public var widgetCount: Int {
        sections.reduce(0) { sectionTotal, section in
            sectionTotal
                + section.rows.reduce(0) { rowTotal, row in
                    rowTotal + row.widgets.count
                }
        }
    }

    public init(
        version: Int = DashboardDocument.latestVersion,
        dashboard: String,
        title: String,
        project: String? = nil,
        range: String = DashboardDocument.defaultRange,
        refresh: String = DashboardDocument.defaultRefresh,
        variables: [DashboardVariable] = [],
        glance: DashboardGlanceConfig? = nil,
        queries: [String: DashboardNamedQuery] = [:],
        formulas: [String: String] = [:],
        sections: [DashboardSection],
        unknownFields: [String: JSONValue] = [:],
        rawJSON: Data? = nil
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
        self.unknownFields = unknownFields
        if let rawJSON {
            self.rawJSON = rawJSON
        } else {
            self.rawJSON = DashboardCanonicalJSON.encodeDocumentFallback(
                DashboardCanonicalJSON.DocumentInput(
                    version: version,
                    dashboard: dashboard,
                    title: title,
                    project: project,
                    range: range,
                    refresh: refresh,
                    variables: variables,
                    glance: glance,
                    queries: queries,
                    formulas: formulas,
                    sections: sections,
                    unknownFields: unknownFields
                )
            )
        }
    }
}

/// Board-scoped template variable substituted via `$name` in query and widget filters.
public struct DashboardVariable: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let from: DashboardVariableSource?
    public let values: [String]
    public let defaultValue: String?
    public let unknownFields: [String: JSONValue]

    public init(
        name: String,
        from: DashboardVariableSource? = nil,
        values: [String] = [],
        defaultValue: String? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.name = name
        self.from = from
        self.values = values
        self.defaultValue = defaultValue
        self.unknownFields = unknownFields
    }
}

/// Configuration for chromeless wall-mounted iPad glance mode.
public struct DashboardGlanceConfig: Sendable, Hashable {
    public let sections: [String]
    public let dimAfter: String?
    public let alertTakeover: DashboardAlertTakeoverLevel?
    public let unknownFields: [String: JSONValue]

    public init(
        sections: [String] = [],
        dimAfter: String? = nil,
        alertTakeover: DashboardAlertTakeoverLevel? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.sections = sections
        self.dimAfter = dimAfter
        self.alertTakeover = alertTakeover
        self.unknownFields = unknownFields
    }
}

/// Reusable named metric or log query referenced by dashboard widgets and formulas.
public struct DashboardNamedQuery: Sendable, Hashable {
    public let project: String?
    public let source: DashboardQuerySource?
    public let metric: String?
    public let search: String?
    public let levels: [LogLevel]
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let top: Int?
    public let aggregation: MetricAggregation?
    public let step: String?
    public let range: String?
    public let unknownFields: [String: JSONValue]

    public init(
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
        unknownFields: [String: JSONValue] = [:]
    ) {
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
        self.unknownFields = unknownFields
    }
}

/// Named, optionally collapsible container of dashboard rows.
public struct DashboardSection: Sendable, Hashable, Identifiable {
    public let id: String
    public let title: String
    public let collapsed: Bool
    public let rows: [DashboardRow]
    public let unknownFields: [String: JSONValue]

    public init(
        id: String,
        title: String,
        collapsed: Bool = false,
        rows: [DashboardRow],
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.id = id
        self.title = title
        self.collapsed = collapsed
        self.rows = rows
        self.unknownFields = unknownFields
    }
}

/// Horizontal sequence of widgets laid out across 12 columns inside a ``DashboardSection``.
public struct DashboardRow: Sendable, Hashable {
    public let height: DashboardRowHeight
    public let widgets: [DashboardWidget]
    public let unknownFields: [String: JSONValue]

    public init(
        height: DashboardRowHeight,
        widgets: [DashboardWidget],
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.height = height
        self.widgets = widgets
        self.unknownFields = unknownFields
    }
}
