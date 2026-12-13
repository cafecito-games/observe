// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func decodeFunnelSteps(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardFunnelStep] {
        guard let rawValue = object["steps"] else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of funnel steps")
        }
        return try elements.enumerated().map { index, element in
            try decodeFunnelStepEntry(element, path: "\(path)[\(index)]")
        }
    }

    private static func decodeFunnelStepEntry(
        _ element: JSONValue,
        path: String
    ) throws -> DashboardFunnelStep {
        guard case .object(let stepObject) = element else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let labelPath = joinPath(path, "label")
        guard let rawLabel = stepObject["label"], case .string(let labelText) = rawLabel else {
            throw decodingFailure(path: labelPath, reason: "required string is missing or invalid")
        }
        guard !labelText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: labelPath, reason: "required string must not be empty")
        }
        let identifier = try decodeStrictOptionalFunnelStepString(
            in: stepObject,
            key: "id",
            path: joinPath(path, "id")
        )
        let query = try decodeStrictOptionalFunnelStepString(
            in: stepObject,
            key: "query",
            path: joinPath(path, "query")
        )
        let formula = try decodeStrictOptionalFunnelStepString(
            in: stepObject,
            key: "formula",
            path: joinPath(path, "formula")
        )
        let aggregation: MetricAggregation? = try optionalStrictEnum(
            in: stepObject,
            key: "agg",
            path: joinPath(path, "agg")
        )
        return DashboardFunnelStep(
            id: identifier,
            label: labelText,
            query: query,
            formula: formula,
            aggregation: aggregation,
            unknownFields: extractUnknownFields(from: stepObject, knownKeys: funnelStepKnownKeys)
        )
    }

    private static func decodeStrictOptionalFunnelStepString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        guard !stringValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: path, reason: "must not be empty")
        }
        return stringValue
    }
}
