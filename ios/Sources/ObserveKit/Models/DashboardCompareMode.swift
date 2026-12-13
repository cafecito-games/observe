// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Supported historical comparison modes for `stat` (`previous_window`) and `timeseries`
/// (`previous_window` or a positive Go duration offset such as `"24h"` or `"168h"`).
public enum DashboardCompareMode: RawRepresentable, Sendable, Hashable, Codable {
    case previousWindow
    case offset(String)

    public var rawValue: String {
        switch self {
        case .previousWindow:
            return "previous_window"
        case .offset(let duration):
            return duration
        }
    }

    /// Explicit positive duration offset in seconds, or `nil` for `.previousWindow` or an invalid duration.
    public var explicitOffsetSeconds: TimeInterval? {
        switch self {
        case .previousWindow:
            return nil
        case .offset(let duration):
            return DashboardDurationParser.parsePositiveDuration(duration)
        }
    }

    public init?(rawValue: String) {
        if rawValue == "previous_window" {
            self = .previousWindow
            return
        }
        guard DashboardDurationParser.parsePositiveDuration(rawValue) != nil else {
            return nil
        }
        self = .offset(rawValue)
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let rawValue = try container.decode(String.self)
        guard let parsed = Self(rawValue: rawValue) else {
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Unsupported dashboard compare mode '\(rawValue)'"
            )
        }
        self = parsed
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}
