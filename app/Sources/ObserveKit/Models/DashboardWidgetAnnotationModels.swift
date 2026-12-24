// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Supported event marker categories overlaid onto `timeseries` widgets.
public enum DashboardAnnotationKind: String, Sendable, Hashable, CaseIterable, Codable {
    case deployment
    case incident

    /// Plural category label shown in legend and unavailable status chrome when `label` is omitted.
    public var defaultCategoryLabel: String {
        switch self {
        case .deployment:
            return "Deployments"
        case .incident:
            return "Incidents"
        }
    }

    /// Singular event name used as final fallback when a log record yields no label text.
    public var singularLabel: String {
        switch self {
        case .deployment:
            return "Deployment"
        case .incident:
            return "Incident"
        }
    }
}

/// Bounded event annotation overlay sourced from a declared `source: logs` named query on a
/// `timeseries` widget.
public struct DashboardWidgetAnnotation: Sendable, Hashable {
    /// Maximum number of annotation sources permitted on one `timeseries` widget.
    public static let maxPerWidget = 4
    /// Default maximum number of log events fetched per refresh when `limit` is omitted or zero.
    public static let defaultLimit = 50
    /// Hard upper bound for `limit` per annotation source.
    public static let maxLimit = 200

    public let query: String
    public let kind: DashboardAnnotationKind
    public let label: String?
    public let labelField: String?
    public let limit: Int?
    public let unknownFields: [String: JSONValue]

    /// Effective bounded fetch limit, defaulting to ``defaultLimit`` when omitted or zero.
    public var effectiveLimit: Int {
        guard let limit, limit > 0 else {
            return Self.defaultLimit
        }
        return min(limit, Self.maxLimit)
    }

    /// Display category label for legend and unavailable status pills.
    public var displayCategoryLabel: String {
        if let label {
            let trimmed = label.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return trimmed
            }
        }
        return kind.defaultCategoryLabel
    }

    public init(
        query: String,
        kind: DashboardAnnotationKind,
        label: String? = nil,
        labelField: String? = nil,
        limit: Int? = nil,
        unknownFields: [String: JSONValue] = [:]
    ) {
        self.query = query
        self.kind = kind
        self.label = label
        self.labelField = labelField
        self.limit = limit
        self.unknownFields = unknownFields
    }
}
