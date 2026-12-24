// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Lossless JSON decoder for Observe dashboard records and documents.
///
/// Decodes raw response bytes directly into a lossless ``JSONValue`` tree before projecting
/// known version-1 fields into typed domain models. Unrecognized additive fields and future
/// widget types survive verbatim without failing sibling widgets or dropping raw JSON bytes.
public enum DashboardDecoder: Sendable {
    /// Maximum response payload size accepted by default when decoding a dashboard (8 MiB).
    public static let defaultMaxResponseBytes = 8 * 1024 * 1024

    internal static let recordKnownKeys: Set<String> = [
        "name", "revision", "created_at", "updated_at", "updated_by", "document",
    ]

    internal static let documentKnownKeys: Set<String> = [
        "version", "dashboard", "title", "project", "range", "refresh",
        "variables", "glance", "queries", "formulas", "sections",
    ]

    internal static let variableKnownKeys: Set<String> = ["name", "from", "values", "default"]
    internal static let glanceKnownKeys: Set<String> = ["sections", "dim_after", "alert_takeover"]
    internal static let namedQueryKnownKeys: Set<String> = [
        "project", "source", "metric", "q", "levels", "where",
        "group_by", "top", "agg", "step", "range",
    ]
    internal static let sectionKnownKeys: Set<String> = ["id", "title", "collapsed", "rows"]
    internal static let rowKnownKeys: Set<String> = ["height", "widgets"]
    internal static let colourThresholdsKnownKeys: Set<String> = [
        "warn_above", "critical_above", "warn_below", "critical_below",
    ]
    internal static let thresholdRuleKnownKeys: Set<String> = ["op", "value", "label"]
    internal static let diagramBindingKnownKeys: Set<String> = [
        "target", "label", "query", "formula", "agg", "agg_order", "unit",
        "warn_above", "critical_above", "warn_below", "critical_below",
    ]
    internal static let stateMappingKnownKeys: Set<String> = ["label", "tone", "value", "min", "max"]
    internal static let tableColumnKnownKeys: Set<String> = [
        "id", "label", "query", "formula", "agg", "agg_order", "unit", "sparkline", "colour_by",
    ]
    internal static let tableSortKnownKeys: Set<String> = ["column", "direction"]
    internal static let widgetAnnotationKnownKeys: Set<String> = ["query", "kind", "label", "label_field", "limit"]
    internal static let funnelStepKnownKeys: Set<String> = ["id", "label", "query", "formula", "agg"]
    internal static let unsupportedWidgetHeaderKeys: Set<String> = ["type", "title", "span"]

    internal static let widgetKnownKeys: Set<String> = [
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

    /// Losslessly decodes a stored ``DashboardRecord`` from raw `GET /v1/dashboards/{name}` bytes.
    public static func decodeRecord(
        from data: Data,
        expectedName: String? = nil,
        maxBytes: Int = defaultMaxResponseBytes
    ) throws -> DashboardRecord {
        let rootObject = try parseBoundedRootObject(from: data, maxBytes: maxBytes)
        let name = try requireIdentifierString(in: rootObject, key: "name", path: "name")
        if let expectedName {
            let trimmedExpected = expectedName.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedExpected.isEmpty, expectedName == trimmedExpected, name == trimmedExpected else {
                let message =
                    "Dashboard identity mismatch: response name '\(name)' "
                    + "does not match requested '\(expectedName)'."
                throw ObserveError.decodingFailed(message: message)
            }
        }

        let revision = try requirePositiveInt64(in: rootObject, key: "revision", path: "revision")
        let createdAt = try requireTimestamp(in: rootObject, key: "created_at", path: "created_at")
        let updatedAt = try requireTimestamp(in: rootObject, key: "updated_at", path: "updated_at")
        let updatedBy = try requireString(in: rootObject, key: "updated_by", path: "updated_by")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let documentObject = try requireObject(in: rootObject, key: "document", path: "document")
        let document = try decodeDocumentObject(documentObject, path: "document")

        guard name == document.dashboard else {
            let message =
                "Dashboard identity mismatch: response name '\(name)' "
                + "differs from document.dashboard '\(document.dashboard)'."
            throw ObserveError.decodingFailed(message: message)
        }

        let canonicalRecordData = try DashboardCanonicalJSON.encode(rootObject)
        return DashboardRecord(
            name: name,
            revision: revision,
            createdAt: createdAt,
            updatedAt: updatedAt,
            updatedBy: updatedBy,
            document: document,
            unknownFields: extractUnknownFields(from: rootObject, knownKeys: recordKnownKeys),
            rawJSON: canonicalRecordData
        )
    }

    /// Losslessly decodes a standalone ``DashboardDocument`` from canonical or wire JSON bytes.
    public static func decodeDocument(
        from data: Data,
        maxBytes: Int = defaultMaxResponseBytes
    ) throws -> DashboardDocument {
        let rootObject = try parseBoundedRootObject(from: data, maxBytes: maxBytes)
        return try decodeDocumentObject(rootObject, path: "")
    }
}

extension DashboardDecoder {
    private static func parseBoundedRootObject(
        from data: Data,
        maxBytes: Int
    ) throws -> [String: JSONValue] {
        guard maxBytes > 0 else {
            throw ObserveError.decodingFailed(message: "Dashboard max response size must be positive.")
        }
        guard !data.isEmpty else {
            throw ObserveError.decodingFailed(message: "Dashboard response body is empty.")
        }
        guard data.count <= maxBytes else {
            throw ObserveError.decodingFailed(
                message: "Dashboard response exceeds maximum allowed size of \(maxBytes) bytes."
            )
        }

        let decodedValue: JSONValue
        do {
            decodedValue = try JSONDecoder().decode(JSONValue.self, from: data)
        } catch {
            throw ObserveError.decodingFailed(
                message: "Malformed dashboard JSON: \(ObserveError.classify(error).localizedDescription)"
            )
        }

        try DashboardCanonicalJSON.validateFiniteNumbers(in: decodedValue, path: "")
        guard case .object(let rootObject) = decodedValue else {
            throw ObserveError.decodingFailed(message: "Dashboard payload must be a JSON object.")
        }
        return rootObject
    }

    private static func decodeDocumentObject(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DashboardDocument {
        let version = try requirePositiveInt(in: object, key: "version", path: joinPath(path, "version"))
        let dashboard = try requireIdentifierString(in: object, key: "dashboard", path: joinPath(path, "dashboard"))
        let title = try requireNonEmptyString(in: object, key: "title", path: joinPath(path, "title"))
        let project = try optionalNonEmptyString(in: object, key: "project", path: joinPath(path, "project"))
        let range = try optionalDurationString(
            in: object,
            key: "range",
            defaultValue: DashboardDocument.defaultRange,
            path: joinPath(path, "range")
        )
        let refresh = try optionalDurationString(
            in: object,
            key: "refresh",
            defaultValue: DashboardDocument.defaultRefresh,
            path: joinPath(path, "refresh")
        )
        let variables = try decodeVariables(in: object, path: joinPath(path, "variables"))
        let glance = try decodeGlanceConfig(in: object, path: joinPath(path, "glance"))
        let queries = try decodeNamedQueries(in: object, path: joinPath(path, "queries"))
        let formulas = try optionalStringDictionary(
            in: object,
            key: "formulas",
            requireNonEmptyKeys: true,
            path: joinPath(path, "formulas")
        )
        let sections = try decodeSections(in: object, path: joinPath(path, "sections"))
        let canonicalJSON = try DashboardCanonicalJSON.encode(object)

        return DashboardDocument(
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
            unknownFields: extractUnknownFields(from: object, knownKeys: documentKnownKeys),
            rawJSON: canonicalJSON
        )
    }

    private static func decodeVariables(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardVariable] {
        guard let rawValue = object["variables"], rawValue != .null else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of variables")
        }
        return try elements.enumerated().map { index, element in
            let itemPath = "\(path)[\(index)]"
            guard case .object(let variableObject) = element else {
                throw decodingFailure(path: itemPath, reason: "expected JSON object")
            }
            let name = try requireIdentifierString(
                in: variableObject,
                key: "name",
                path: joinPath(itemPath, "name")
            )
            let from: DashboardVariableSource? = try optionalEnum(
                in: variableObject,
                key: "from",
                path: joinPath(itemPath, "from")
            )
            let values = try optionalStringArray(
                in: variableObject,
                key: "values",
                path: joinPath(itemPath, "values")
            )
            let defaultValue = try optionalNonEmptyString(
                in: variableObject,
                key: "default",
                path: joinPath(itemPath, "default")
            )
            return DashboardVariable(
                name: name,
                from: from,
                values: values,
                defaultValue: defaultValue,
                unknownFields: extractUnknownFields(from: variableObject, knownKeys: variableKnownKeys)
            )
        }
    }

    private static func decodeGlanceConfig(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardGlanceConfig? {
        guard let rawValue = object["glance"], rawValue != .null else {
            return nil
        }
        guard case .object(let glanceObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let sections = try optionalStringArray(
            in: glanceObject,
            key: "sections",
            path: joinPath(path, "sections")
        )
        let dimAfter = try optionalNonEmptyString(
            in: glanceObject,
            key: "dim_after",
            path: joinPath(path, "dim_after")
        )
        let alertTakeover: DashboardAlertTakeoverLevel? = try optionalEnum(
            in: glanceObject,
            key: "alert_takeover",
            path: joinPath(path, "alert_takeover")
        )
        return DashboardGlanceConfig(
            sections: sections,
            dimAfter: dimAfter,
            alertTakeover: alertTakeover,
            unknownFields: extractUnknownFields(from: glanceObject, knownKeys: glanceKnownKeys)
        )
    }

    private static func decodeNamedQueries(
        in object: [String: JSONValue],
        path: String
    ) throws -> [String: DashboardNamedQuery] {
        guard let rawValue = object["queries"], rawValue != .null else {
            return [:]
        }
        guard case .object(let queryMap) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object of named queries")
        }
        var decoded: [String: DashboardNamedQuery] = [:]
        decoded.reserveCapacity(queryMap.count)
        for queryName in queryMap.keys.sorted() {
            let trimmedName = queryName.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedName.isEmpty, queryName == trimmedName else {
                throw decodingFailure(path: path, reason: "query name '\(queryName)' must be a non-empty identifier")
            }
            let queryPath = joinPath(path, queryName)
            guard case .object(let queryObject) = queryMap[queryName] else {
                throw decodingFailure(path: queryPath, reason: "expected JSON object")
            }
            decoded[queryName] = try decodeNamedQuery(queryObject, path: queryPath)
        }
        return decoded
    }

    private static func decodeNamedQuery(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DashboardNamedQuery {
        DashboardNamedQuery(
            project: try optionalNonEmptyString(in: object, key: "project", path: joinPath(path, "project")),
            source: try optionalEnum(in: object, key: "source", path: joinPath(path, "source")),
            metric: try optionalNonEmptyString(in: object, key: "metric", path: joinPath(path, "metric")),
            search: try optionalNonEmptyString(in: object, key: "q", path: joinPath(path, "q")),
            levels: try optionalLogLevels(in: object, key: "levels", path: joinPath(path, "levels")),
            whereFilters: try optionalStringDictionary(
                in: object,
                key: "where",
                requireNonEmptyKeys: false,
                path: joinPath(path, "where")
            ),
            groupBy: try optionalStringArray(in: object, key: "group_by", path: joinPath(path, "group_by")),
            top: try optionalNonNegativeInt(in: object, key: "top", path: joinPath(path, "top")),
            aggregation: try optionalEnum(in: object, key: "agg", path: joinPath(path, "agg")),
            step: try optionalNonEmptyString(in: object, key: "step", path: joinPath(path, "step")),
            range: try optionalNonEmptyString(in: object, key: "range", path: joinPath(path, "range")),
            unknownFields: extractUnknownFields(from: object, knownKeys: namedQueryKnownKeys)
        )
    }

    private static func decodeSections(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardSection] {
        guard let rawValue = object["sections"], case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "required array of sections is missing or invalid")
        }
        var seenIDs: Set<String> = []
        return try elements.enumerated().map { index, element in
            let sectionPath = "\(path)[\(index)]"
            guard case .object(let sectionObject) = element else {
                throw decodingFailure(path: sectionPath, reason: "expected JSON object")
            }
            let sectionID = try requireIdentifierString(
                in: sectionObject,
                key: "id",
                path: joinPath(sectionPath, "id")
            )
            guard seenIDs.insert(sectionID).inserted else {
                throw decodingFailure(
                    path: joinPath(sectionPath, "id"),
                    reason: "duplicate section id '\(sectionID)'"
                )
            }
            let title = try requireNonEmptyString(
                in: sectionObject,
                key: "title",
                path: joinPath(sectionPath, "title")
            )
            let collapsed = try optionalBool(
                in: sectionObject,
                key: "collapsed",
                defaultValue: false,
                path: joinPath(sectionPath, "collapsed")
            )
            let rows = try decodeRows(
                in: sectionObject,
                sectionID: sectionID,
                path: joinPath(sectionPath, "rows")
            )
            return DashboardSection(
                id: sectionID,
                title: title,
                collapsed: collapsed,
                rows: rows,
                unknownFields: extractUnknownFields(from: sectionObject, knownKeys: sectionKnownKeys)
            )
        }
    }

    internal static func extractUnknownFields(
        from object: [String: JSONValue],
        knownKeys: Set<String>
    ) -> [String: JSONValue] {
        var extra: [String: JSONValue] = [:]
        for (key, value) in object where !knownKeys.contains(key) {
            extra[key] = value
        }
        return extra
    }

    internal static func joinPath(_ parent: String, _ child: String) -> String {
        parent.isEmpty ? child : "\(parent).\(child)"
    }

    internal static func decodingFailure(path: String, reason: String) -> ObserveError {
        ObserveError.decodingFailed(message: "Invalid dashboard field '\(path)': \(reason)")
    }
}
