// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Selects how ordered conversion funnel stages are arranged on regular-width cards.
public enum DashboardFunnelLayout: String, Sendable, Hashable, CaseIterable, Codable {
    case vertical
    case horizontal
}

/// Defines one ordered conversion stage inside a `funnel` widget.
public struct DashboardFunnelStep: Sendable, Hashable {
    /// Maximum ordered conversion stages allowed on a single `funnel` widget.
    public static let maxStepsPerWidget = 20

    public let id: String?
    public let label: String
    public let query: String?
    public let formula: String?
    public let aggregation: MetricAggregation?
    public let unknownFields: [String: JSONValue]

    public init(
        id: String? = nil,
        label: String,
        query: String? = nil,
        formula: String? = nil,
        aggregation: MetricAggregation? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.id = id
        self.label = label
        self.query = query
        self.formula = formula
        self.aggregation = aggregation
        self.unknownFields = unknownFields
    }

    /// Reports whether `identifier` matches `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`.
    public static func isValidStepID(_ identifier: String) -> Bool {
        let bytes = Array(identifier.utf8)
        guard !bytes.isEmpty, bytes.count <= 64 else {
            return false
        }
        guard isASCIIAlphaNumeric(bytes[0]) else {
            return false
        }
        return bytes.dropFirst().allSatisfy { byte in
            isASCIIAlphaNumeric(byte) || byte == UInt8(ascii: "_") || byte == UInt8(ascii: "-")
        }
    }

    private static func isASCIIAlphaNumeric(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "Z"))
            || (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }
}
