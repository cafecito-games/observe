// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func decodeDiagramBindings(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardDiagramBinding] {
        guard let rawValue = object["bindings"] else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of diagram bindings")
        }
        return try elements.enumerated().map { index, element in
            let itemPath = "\(path)[\(index)]"
            guard case .object(let bindingObject) = element else {
                throw decodingFailure(path: itemPath, reason: "expected JSON object")
            }
            return try decodeDiagramBinding(bindingObject, path: itemPath)
        }
    }

    private static func decodeDiagramBinding(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DashboardDiagramBinding {
        let target = try requireIdentifierString(in: object, key: "target", path: joinPath(path, "target"))
        let label = try optionalNonEmptyString(in: object, key: "label", path: joinPath(path, "label"))
        let query = try decodeStrictOptionalString(in: object, key: "query", path: joinPath(path, "query"))
        let formula = try decodeStrictOptionalString(in: object, key: "formula", path: joinPath(path, "formula"))
        let aggregation: MetricAggregation? = try optionalStrictEnum(
            in: object,
            key: "agg",
            path: joinPath(path, "agg")
        )
        let aggregationOrder: DashboardAggregationOrder? = try optionalStrictEnum(
            in: object,
            key: "agg_order",
            path: joinPath(path, "agg_order")
        )
        let unit = try optionalNonEmptyString(in: object, key: "unit", path: joinPath(path, "unit"))
        let warnAbove = try optionalFiniteDouble(
            in: object,
            key: "warn_above",
            path: joinPath(path, "warn_above")
        )
        let criticalAbove = try optionalFiniteDouble(
            in: object,
            key: "critical_above",
            path: joinPath(path, "critical_above")
        )
        let warnBelow = try optionalFiniteDouble(
            in: object,
            key: "warn_below",
            path: joinPath(path, "warn_below")
        )
        let criticalBelow = try optionalFiniteDouble(
            in: object,
            key: "critical_below",
            path: joinPath(path, "critical_below")
        )
        return DashboardDiagramBinding(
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
            unknownFields: extractUnknownFields(from: object, knownKeys: diagramBindingKnownKeys)
        )
    }

    private static func decodeStrictOptionalString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected non-empty string")
        }
        guard !stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: path, reason: "must not be empty")
        }
        return stringValue
    }

    internal static func decodeColourThresholds(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardColourThresholds? {
        guard let rawValue = object["colour_by"], rawValue != .null else {
            return nil
        }
        guard case .object(let colourObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        return DashboardColourThresholds(
            warnAbove: try optionalFiniteDouble(
                in: colourObject, key: "warn_above", path: joinPath(path, "warn_above")),
            criticalAbove: try optionalFiniteDouble(
                in: colourObject,
                key: "critical_above",
                path: joinPath(path, "critical_above")
            ),
            warnBelow: try optionalFiniteDouble(
                in: colourObject, key: "warn_below", path: joinPath(path, "warn_below")),
            criticalBelow: try optionalFiniteDouble(
                in: colourObject,
                key: "critical_below",
                path: joinPath(path, "critical_below")
            ),
            unknownFields: extractUnknownFields(from: colourObject, knownKeys: colourThresholdsKnownKeys)
        )
    }

    internal static func decodeThresholdRule(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardThresholdRule? {
        guard let rawValue = object["threshold"], rawValue != .null else {
            return nil
        }
        guard case .object(let thresholdObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let op: DashboardThresholdOperator = try requireEnum(
            in: thresholdObject,
            key: "op",
            path: joinPath(path, "op")
        )
        let value = try requireFiniteDouble(in: thresholdObject, key: "value", path: joinPath(path, "value"))
        let label = try optionalNonEmptyString(in: thresholdObject, key: "label", path: joinPath(path, "label"))
        return DashboardThresholdRule(
            op: op,
            value: value,
            label: label,
            unknownFields: extractUnknownFields(from: thresholdObject, knownKeys: thresholdRuleKnownKeys)
        )
    }
}
