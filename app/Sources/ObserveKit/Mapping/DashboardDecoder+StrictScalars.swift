// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal struct DecodedStatComparisonVisualization {
        let compareOffset: String?
        let compareDisplay: DashboardCompareDisplay?
        let trendPolarity: DashboardTrendPolarity?
        let target: Double?
    }

    internal static func decodeStatComparisonVisualization(
        _ object: [String: JSONValue],
        path: String
    ) throws -> DecodedStatComparisonVisualization {
        DecodedStatComparisonVisualization(
            compareOffset: try decodeStrictOptionalPositiveDuration(
                in: object,
                key: "compare_offset",
                path: joinPath(path, "compare_offset")
            ),
            compareDisplay: try optionalStrictEnum(
                in: object,
                key: "compare_display",
                path: joinPath(path, "compare_display")
            ),
            trendPolarity: try optionalStrictEnum(
                in: object,
                key: "trend_polarity",
                path: joinPath(path, "trend_polarity")
            ),
            target: try decodeStrictOptionalPositiveDouble(
                in: object,
                key: "target",
                path: joinPath(path, "target")
            )
        )
    }

    internal static func decodeStrictOptionalPositiveDuration(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected positive duration string")
        }
        guard TimeRange.parsePositiveGoDuration(stringValue) != nil else {
            throw decodingFailure(
                path: path,
                reason: "must be a positive Go duration string (got '\(stringValue)')"
            )
        }
        return stringValue
    }

    internal static func decodeStrictOptionalPositiveDouble(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Double? {
        guard let rawValue = object[key] else {
            return nil
        }
        guard rawValue != .null else {
            throw decodingFailure(path: path, reason: "must be a positive finite number, not null")
        }
        guard let value = try optionalFiniteDouble(in: object, key: key, path: path),
            value.isFinite,
            value > 0
        else {
            throw decodingFailure(path: path, reason: "must be a positive finite number")
        }
        return value
    }
}
