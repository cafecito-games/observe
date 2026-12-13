// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func requireStrictEnum<EnumType: RawRepresentable>(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> EnumType where EnumType.RawValue == String {
        guard let parsed: EnumType = try optionalStrictEnum(in: object, key: key, path: path) else {
            throw decodingFailure(path: path, reason: "required string is missing")
        }
        return parsed
    }

    internal static func decodeWidgetAnnotations(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardWidgetAnnotation] {
        guard let rawValue = object["annotations"] else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of annotations")
        }
        return try elements.enumerated().map { index, element in
            try decodeWidgetAnnotation(element, path: "\(path)[\(index)]")
        }
    }

    private static func decodeWidgetAnnotation(
        _ element: JSONValue,
        path itemPath: String
    ) throws -> DashboardWidgetAnnotation {
        guard case .object(let annotationObject) = element else {
            throw decodingFailure(path: itemPath, reason: "expected JSON object")
        }
        let query = try requireIdentifierString(
            in: annotationObject,
            key: "query",
            path: joinPath(itemPath, "query")
        )
        let kind: DashboardAnnotationKind = try requireStrictEnum(
            in: annotationObject,
            key: "kind",
            path: joinPath(itemPath, "kind")
        )
        let rawLabel = try optionalVerbatimString(
            in: annotationObject,
            key: "label",
            path: joinPath(itemPath, "label")
        )
        let label = rawLabel.flatMap { $0.isEmpty ? nil : $0 }
        let rawLabelField = try optionalVerbatimString(
            in: annotationObject,
            key: "label_field",
            path: joinPath(itemPath, "label_field")
        )
        let labelField = rawLabelField.flatMap { $0.isEmpty ? nil : $0 }
        let limitPath = joinPath(itemPath, "limit")
        if let rawLimit = annotationObject["limit"], rawLimit == .null {
            throw decodingFailure(
                path: limitPath,
                reason: "expected integer between 0 and \(DashboardWidgetAnnotation.maxLimit)"
            )
        }
        let limit = try optionalBoundedInt(
            in: annotationObject,
            key: "limit",
            range: 0...DashboardWidgetAnnotation.maxLimit,
            path: limitPath
        )
        return DashboardWidgetAnnotation(
            query: query,
            kind: kind,
            label: label,
            labelField: labelField,
            limit: limit,
            unknownFields: extractUnknownFields(from: annotationObject, knownKeys: widgetAnnotationKnownKeys)
        )
    }
}
