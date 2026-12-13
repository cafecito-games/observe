// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure, deterministic two-space-indented YAML emitter from lossless ``JSONValue`` trees.
///
/// Guarantees stable map-key ordering (canonical dashboard schema order for known structures plus
/// lexicographical order for maps and unknown keys), explicit quoting for all ambiguous YAML 1.1/1.2
/// strings, zero anchors or tags, finite-number verification, and a single trailing newline.
internal enum DashboardYAMLEmitter: Sendable {
    internal enum MappingContext: Sendable {
        case root
        case variable
        case glance
        case namedQueriesMap
        case namedQuery
        case section
        case row
        case widget
        case colourThresholds
        case thresholdRule
        case diagramBinding
        case stateMapping
        case tableColumn
        case tableSort
        case widgetAnnotation
        case funnelStep
        case generic

        func childContext(forKey key: String) -> MappingContext {
            switch (self, key) {
            case (.root, "glance"):
                return .glance
            case (.root, "queries"):
                return .namedQueriesMap
            case (.namedQueriesMap, _):
                return .namedQuery
            case (.widget, "colour_by"), (.tableColumn, "colour_by"):
                return .colourThresholds
            case (.widget, "threshold"):
                return .thresholdRule
            case (.widget, "sort"):
                return .tableSort
            default:
                return .generic
            }
        }

        func arrayElementContext(forKey key: String) -> MappingContext {
            switch (self, key) {
            case (.root, "variables"):
                return .variable
            case (.root, "sections"):
                return .section
            case (.section, "rows"):
                return .row
            case (.row, "widgets"):
                return .widget
            case (.widget, "bindings"):
                return .diagramBinding
            case (.widget, "state_map"):
                return .stateMapping
            case (.widget, "columns"):
                return .tableColumn
            case (.widget, "annotations"):
                return .widgetAnnotation
            case (.widget, "steps"):
                return .funnelStep
            default:
                return .generic
            }
        }

        var preferredKeyOrder: [String] {
            switch self {
            case .root:
                return [
                    "version", "dashboard", "title", "project", "range", "refresh",
                    "variables", "glance", "queries", "formulas", "sections",
                ]
            case .variable:
                return ["name", "from", "values", "default"]
            case .glance:
                return ["sections", "dim_after", "alert_takeover"]
            case .namedQuery:
                return [
                    "project", "source", "metric", "q", "levels", "where",
                    "group_by", "top", "agg", "step", "range",
                ]
            case .section:
                return ["id", "title", "collapsed", "rows"]
            case .row:
                return ["height", "widgets"]
            case .widget:
                return [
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
            case .colourThresholds:
                return ["warn_above", "critical_above", "warn_below", "critical_below"]
            case .thresholdRule:
                return ["op", "value", "label"]
            case .diagramBinding:
                return [
                    "target", "label", "query", "formula", "agg", "agg_order", "unit",
                    "warn_above", "critical_above", "warn_below", "critical_below",
                ]
            case .stateMapping:
                return ["label", "tone", "value", "min", "max"]
            case .tableColumn:
                return [
                    "id", "label", "query", "formula", "agg", "agg_order", "unit", "sparkline", "colour_by",
                ]
            case .tableSort:
                return ["column", "direction"]
            case .widgetAnnotation:
                return ["query", "kind", "label", "label_field", "limit"]
            case .funnelStep:
                return ["id", "label", "query", "formula", "agg"]
            case .namedQueriesMap, .generic:
                return []
            }
        }
    }

    internal static func emit(
        _ rootObject: [String: JSONValue],
        limits: DashboardYAMLLimits = .default
    ) throws -> String {
        var writer = EmitterWriter(limits: limits)
        try writer.emitRootObject(rootObject)
        return writer.finish()
    }
}

private struct EmitterWriter {
    let limits: DashboardYAMLLimits
    var output: String = ""
    var visitedNodes: Int = 0

    mutating func emitRootObject(_ object: [String: JSONValue]) throws {
        try recordNode(depth: 1)
        if object.isEmpty {
            output.append("{}\n")
            return
        }
        try writeMapping(object, indent: 0, depth: 1, context: .root, firstLineAlreadyIndented: false)
    }

    func finish() -> String {
        output.hasSuffix("\n") ? output : output + "\n"
    }

    private mutating func recordNode(depth: Int) throws {
        guard depth <= limits.maxDepth else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .maxDepthExceeded,
                    message: "YAML projection depth exceeds maximum allowed depth of \(limits.maxDepth)."
                )
            )
        }
        visitedNodes += 1
        guard visitedNodes <= limits.maxNodes else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .maxNodesExceeded,
                    message: "YAML projection exceeds maximum allowed node count of \(limits.maxNodes)."
                )
            )
        }
    }

    private mutating func writeMapping(
        _ object: [String: JSONValue],
        indent: Int,
        depth: Int,
        context: DashboardYAMLEmitter.MappingContext,
        firstLineAlreadyIndented: Bool
    ) throws {
        let orderedKeys = DashboardYAMLEmitter.sortedKeys(of: object, context: context)
        let prefix = String(repeating: " ", count: indent)

        for (pairIndex, key) in orderedKeys.enumerated() {
            guard let value = object[key] else {
                continue
            }
            if pairIndex > 0 || !firstLineAlreadyIndented {
                output.append(prefix)
            }
            output.append(DashboardYAMLEmitter.formatKey(key))
            output.append(":")

            try writeMappingValue(
                value,
                indent: indent,
                depth: depth + 1,
                objectContext: context.childContext(forKey: key),
                arrayElementContext: context.arrayElementContext(forKey: key)
            )
        }
    }

    private mutating func writeMappingValue(
        _ value: JSONValue,
        indent: Int,
        depth: Int,
        objectContext: DashboardYAMLEmitter.MappingContext,
        arrayElementContext: DashboardYAMLEmitter.MappingContext
    ) throws {
        try recordNode(depth: depth)
        switch value {
        case .null, .bool, .integer, .double:
            output.append(" ")
            output.append(try DashboardYAMLEmitter.formatInlineScalar(value))
            output.append("\n")
        case .string(let text):
            writeStringValue(text, blockIndent: indent + 2)
        case .array(let elements):
            if elements.isEmpty {
                output.append(" []\n")
            } else {
                output.append("\n")
                try writeSequence(elements, indent: indent + 2, depth: depth, elementContext: arrayElementContext)
            }
        case .object(let childObject):
            if childObject.isEmpty {
                output.append(" {}\n")
            } else {
                output.append("\n")
                try writeMapping(
                    childObject,
                    indent: indent + 2,
                    depth: depth,
                    context: objectContext,
                    firstLineAlreadyIndented: false
                )
            }
        }
    }

    private mutating func writeSequence(
        _ elements: [JSONValue],
        indent: Int,
        depth: Int,
        elementContext: DashboardYAMLEmitter.MappingContext
    ) throws {
        let prefix = String(repeating: " ", count: indent)
        for element in elements {
            try recordNode(depth: depth + 1)
            output.append(prefix)
            switch element {
            case .null, .bool, .integer, .double:
                output.append("- ")
                output.append(try DashboardYAMLEmitter.formatInlineScalar(element))
                output.append("\n")
            case .string(let text):
                output.append("-")
                writeStringValue(text, blockIndent: indent + 2)
            case .array(let nested):
                if nested.isEmpty {
                    output.append("- []\n")
                } else {
                    output.append("-\n")
                    try writeSequence(nested, indent: indent + 2, depth: depth + 1, elementContext: .generic)
                }
            case .object(let childObject):
                if childObject.isEmpty {
                    output.append("- {}\n")
                } else {
                    output.append("- ")
                    try writeMapping(
                        childObject,
                        indent: indent + 2,
                        depth: depth + 1,
                        context: elementContext,
                        firstLineAlreadyIndented: true
                    )
                }
            }
        }
    }

    private mutating func writeStringValue(_ text: String, blockIndent: Int) {
        if DashboardYAMLEmitter.canEmitAsLiteralBlockScalar(text) {
            let trailingNewlines = DashboardYAMLEmitter.trailingNewlineCount(in: text)
            let header = trailingNewlines == 0 ? " |-\n" : (trailingNewlines == 1 ? " |\n" : " |+\n")
            output.append(header)
            let body = trailingNewlines > 0 ? String(text.dropLast()) : text
            let lines = body.split(separator: "\n", omittingEmptySubsequences: false)
            let contentPrefix = String(repeating: " ", count: blockIndent)
            for lineSlice in lines {
                if lineSlice.isEmpty {
                    output.append("\n")
                } else {
                    output.append(contentPrefix)
                    output.append(contentsOf: lineSlice)
                    output.append("\n")
                }
            }
            return
        }

        output.append(" ")
        output.append(DashboardYAMLEmitter.formatSingleLineString(text))
        output.append("\n")
    }
}
