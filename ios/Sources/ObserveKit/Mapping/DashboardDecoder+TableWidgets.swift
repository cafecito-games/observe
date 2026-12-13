// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func decodeTableColumns(
        in object: [String: JSONValue],
        path: String
    ) throws -> [DashboardTableColumn] {
        guard let rawValue = object["columns"] else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of table columns")
        }
        return try elements.enumerated().map { index, element in
            let itemPath = "\(path)[\(index)]"
            guard case .object(let columnObject) = element else {
                throw decodingFailure(path: itemPath, reason: "expected JSON object")
            }
            return try decodeSingleTableColumn(columnObject, path: itemPath)
        }
    }

    private static func decodeSingleTableColumn(
        _ columnObject: [String: JSONValue],
        path itemPath: String
    ) throws -> DashboardTableColumn {
        DashboardTableColumn(
            id: try requireIdentifierString(in: columnObject, key: "id", path: joinPath(itemPath, "id")),
            label: try optionalNonEmptyString(in: columnObject, key: "label", path: joinPath(itemPath, "label")),
            query: try optionalNonEmptyString(in: columnObject, key: "query", path: joinPath(itemPath, "query")),
            formula: try optionalNonEmptyString(
                in: columnObject,
                key: "formula",
                path: joinPath(itemPath, "formula")
            ),
            aggregation: try optionalEnum(in: columnObject, key: "agg", path: joinPath(itemPath, "agg")),
            aggregationOrder: try optionalEnum(
                in: columnObject,
                key: "agg_order",
                path: joinPath(itemPath, "agg_order")
            ),
            unit: try optionalNonEmptyString(in: columnObject, key: "unit", path: joinPath(itemPath, "unit")),
            sparkline: try optionalBool(
                in: columnObject,
                key: "sparkline",
                defaultValue: false,
                path: joinPath(itemPath, "sparkline")
            ),
            colourBy: try decodeColourThresholds(in: columnObject, path: joinPath(itemPath, "colour_by")),
            unknownFields: extractUnknownFields(from: columnObject, knownKeys: tableColumnKnownKeys)
        )
    }

    internal static func decodeTableSort(
        in object: [String: JSONValue],
        path: String
    ) throws -> DashboardTableSort? {
        guard let rawValue = object["sort"] else {
            return nil
        }
        guard case .object(let sortObject) = rawValue else {
            throw decodingFailure(path: path, reason: "expected JSON object")
        }
        let column = try requireIdentifierString(
            in: sortObject,
            key: "column",
            path: joinPath(path, "column")
        )
        let direction: DashboardTableSortDirection? = try optionalStrictEnum(
            in: sortObject,
            key: "direction",
            path: joinPath(path, "direction")
        )
        return DashboardTableSort(
            column: column,
            direction: direction,
            unknownFields: extractUnknownFields(from: sortObject, knownKeys: tableSortKnownKeys)
        )
    }
}
