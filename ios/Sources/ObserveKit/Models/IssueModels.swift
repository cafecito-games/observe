// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Issue triage lifecycle status used both for reads and for `PATCH /v1/issues/{group_id}`.
public enum IssueStatus: String, Sendable, Hashable, CaseIterable, Codable {
    case unresolved
    case resolved
    case ignored
}

/// Severity level for Sentry error events and fingerprinted issue groups.
public enum EventLevel: String, Sendable, Hashable, CaseIterable, Comparable, Codable {
    case debug
    case info
    case warning
    case error
    case fatal

    private var sortOrder: Int {
        switch self {
        case .debug:
            return 0
        case .info:
            return 1
        case .warning:
            return 2
        case .error:
            return 3
        case .fatal:
            return 4
        }
    }

    public static func < (lhs: EventLevel, rhs: EventLevel) -> Bool {
        lhs.sortOrder < rhs.sortOrder
    }

    /// Resolves a wire issue/event level string into a non-optional ``EventLevel``.
    ///
    /// Empty strings default to `.error`, matching Observe's server-side `decodeEvent` rule.
    /// Non-empty unrecognized strings throw ``MappingError``.
    internal static func fromWire(_ rawLevel: String, typeName: String) throws -> EventLevel {
        let normalized = rawLevel.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalized.isEmpty {
            return .error
        }
        switch normalized {
        case "debug":
            return .debug
        case "info":
            return .info
        case "warn", "warning":
            return .warning
        case "error":
            return .error
        case "fatal", "critical":
            return .fatal
        default:
            throw MappingError(
                typeName: typeName,
                field: "level",
                reason: "unrecognized event level '\(rawLevel)'"
            )
        }
    }
}

/// Fingerprinted error issue group returned by `GET /v1/issues`, `GET /v1/issues/{group_id}`,
/// and `PATCH /v1/issues/{group_id}`.
public struct IssueGroup: Sendable, Hashable, Identifiable {
    public var id: String {
        groupID
    }

    public let groupID: String
    public let projectID: String
    public let status: IssueStatus
    public let level: EventLevel
    public let title: String
    public let culprit: String?
    public let service: String?
    public let firstSeen: Date
    public let lastSeen: Date
    public let eventCount: Int64
    public let lastEventID: String
    public let lastRelease: String?
    public let lastEnvironment: String?
    public let gitHubIssues: [ObserveIssueGitHubLink]

    public init(
        groupID: String,
        projectID: String,
        status: IssueStatus,
        level: EventLevel,
        title: String,
        culprit: String? = nil,
        service: String? = nil,
        firstSeen: Date,
        lastSeen: Date,
        eventCount: Int64,
        lastEventID: String,
        lastRelease: String? = nil,
        lastEnvironment: String? = nil,
        gitHubIssues: [ObserveIssueGitHubLink] = []
    ) {
        self.groupID = groupID
        self.projectID = projectID
        self.status = status
        self.level = level
        self.title = title
        self.culprit = culprit
        self.service = service
        self.firstSeen = firstSeen
        self.lastSeen = lastSeen
        self.eventCount = eventCount
        self.lastEventID = lastEventID
        self.lastRelease = lastRelease
        self.lastEnvironment = lastEnvironment
        self.gitHubIssues = gitHubIssues
    }
}

/// Issue group paired with its recent error events returned by `GET /v1/issues/{group_id}`.
public struct IssueDetail: Sendable, Hashable {
    public let issue: IssueGroup
    public let events: [EventRecord]

    public init(issue: IssueGroup, events: [EventRecord]) {
        self.issue = issue
        self.events = events
    }
}

/// Domain-level query specification for `GET /v1/issues`.
public struct IssueQuery: Sendable, Hashable {
    public let project: String?
    public let status: IssueStatus?
    public let level: EventLevel?
    public let service: String?
    public let search: String?
    public let limit: Int?

    public init(
        project: String? = nil,
        status: IssueStatus? = nil,
        level: EventLevel? = nil,
        service: String? = nil,
        search: String? = nil,
        limit: Int? = nil
    ) {
        self.project = project
        self.status = status
        self.level = level
        self.service = service
        self.search = search
        self.limit = limit
    }
}
