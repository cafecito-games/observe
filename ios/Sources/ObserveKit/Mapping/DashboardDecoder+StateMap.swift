// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func decodeStateMap(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardStateMapping] {
        guard let rawValue = object["state_map"] else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of state mappings")
        }
        return try elements.enumerated().map { index, element in
            try decodeStateMappingEntry(element, path: "\(path)[\(index)]")
        }
    }

    private static func decodeStateMappingEntry(
        _ element: JSONValue,
        path: String
    ) throws -> DashboardStateMapping {
        guard case .object(let mappingObject) = element else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let labelPath = joinPath(path, "label")
        guard let rawLabel = mappingObject["label"], case .string(let labelText) = rawLabel else {
            throw decodingFailure(path: labelPath, reason: "required string is missing or invalid")
        }
        guard !labelText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw decodingFailure(path: labelPath, reason: "required string must not be empty")
        }
        let tonePath = joinPath(path, "tone")
        guard
            let tone: DashboardStateTone = try optionalStrictEnum(
                in: mappingObject,
                key: "tone",
                path: tonePath
            )
        else {
            throw decodingFailure(path: tonePath, reason: "required tone is missing")
        }
        let value = try optionalStrictFiniteDouble(
            in: mappingObject,
            key: "value",
            path: joinPath(path, "value")
        )
        let minBound = try optionalStrictFiniteDouble(
            in: mappingObject,
            key: "min",
            path: joinPath(path, "min")
        )
        let maxBound = try optionalStrictFiniteDouble(
            in: mappingObject,
            key: "max",
            path: joinPath(path, "max")
        )
        return DashboardStateMapping(
            label: labelText,
            tone: tone,
            value: value,
            min: minBound,
            max: maxBound,
            unknownFields: extractUnknownFields(from: mappingObject, knownKeys: stateMappingKnownKeys)
        )
    }

    private static func optionalStrictFiniteDouble(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Double? {
        guard let rawValue = object[key] else {
            return nil
        }
        switch rawValue {
        case .integer(let integerValue):
            return Double(integerValue)
        case .double(let doubleValue):
            guard doubleValue.isFinite else {
                throw decodingFailure(path: path, reason: "must be a finite number")
            }
            return doubleValue
        default:
            throw decodingFailure(path: path, reason: "expected finite number")
        }
    }
}
