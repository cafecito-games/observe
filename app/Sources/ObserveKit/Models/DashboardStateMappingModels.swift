// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Semantic visual tones for `state_timeline` intervals.
public enum DashboardStateTone: String, Sendable, Hashable, CaseIterable, Codable {
    case healthy
    case warning
    case critical
    case info
    case neutral
}

/// Maps either an exact finite numeric code (`value`) or a half-open numeric range (`[min, max)`)
/// to a labeled state on a `state_timeline` widget.
public struct DashboardStateMapping: Sendable, Hashable {
    public let label: String
    public let tone: DashboardStateTone
    public let value: Double?
    public let min: Double?
    public let max: Double?
    public let unknownFields: [String: JSONValue]

    public init(
        label: String,
        tone: DashboardStateTone,
        value: Double? = nil,
        min: Double? = nil,
        max: Double? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.label = label
        self.tone = tone
        self.value = value
        self.min = min
        self.max = max
        self.unknownFields = unknownFields
    }
}
