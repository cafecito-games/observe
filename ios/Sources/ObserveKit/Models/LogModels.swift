// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Structured log severity level ordered from lowest (`.trace`) to highest (`.fatal`).
public enum LogLevel: String, Sendable, Hashable, CaseIterable, Comparable, Codable {
    case trace
    case debug
    case info
    case warn
    case error
    case fatal

    /// Canonical OpenTelemetry severity number corresponding to this log level.
    public var defaultSeverity: Int {
        switch self {
        case .trace:
            return 1
        case .debug:
            return 5
        case .info:
            return 9
        case .warn:
            return 13
        case .error:
            return 17
        case .fatal:
            return 21
        }
    }

    private var sortOrder: Int {
        defaultSeverity
    }

    public static func < (lhs: LogLevel, rhs: LogLevel) -> Bool {
        lhs.sortOrder < rhs.sortOrder
    }

    /// Resolves a wire `level` string and `severity` integer into a non-optional ``LogLevel``.
    ///
    /// Empty or whitespace-only wire levels fall back to `severity` thresholds (or `.info` when `severity == 0`),
    /// matching Observe's server-side normalization. Non-empty unrecognized values throw ``MappingError``.
    internal static func fromWire(
        level rawLevel: String,
        severity: Int,
        typeName: String = "LogRecord"
    ) throws -> LogLevel {
        guard severity >= 0 else {
            throw MappingError(
                typeName: typeName,
                field: "severity",
                reason: "must be non-negative (got \(severity))"
            )
        }

        let normalized = rawLevel.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalized.isEmpty {
            return fromSeverity(severity)
        }

        switch normalized {
        case "trace":
            return .trace
        case "debug":
            return .debug
        case "info":
            return .info
        case "warn", "warning":
            return .warn
        case "error":
            return .error
        case "fatal", "critical":
            return .fatal
        default:
            throw MappingError(
                typeName: typeName,
                field: "level",
                reason: "unrecognized log level '\(rawLevel)'"
            )
        }
    }

    internal static func fromSeverity(_ severity: Int) -> LogLevel {
        switch severity {
        case 21...:
            return .fatal
        case 17..<21:
            return .error
        case 13..<17:
            return .warn
        case 9..<13:
            return .info
        case 5..<9:
            return .debug
        case 1..<5:
            return .trace
        default:
            return .info
        }
    }
}

/// A single structured log record returned by `GET /v1/logs`, `GET /v1/logs/tail`, or `GET /v1/traces/{trace_id}`.
public struct LogRecord: Sendable, Hashable, Identifiable {
    /// Server-assigned SQLite row identifier when present.
    public let recordID: Int64?

    public var id: String {
        if let recordID {
            return String(recordID)
        }
        return "\(projectID)|\(timestamp.timeIntervalSinceReferenceDate)|\(level.rawValue)|\(spanID ?? "")|\(body)"
    }

    public let timestamp: Date
    public let projectID: String
    public let level: LogLevel
    public let severity: Int
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let traceID: String?
    public let spanID: String?
    public let body: String
    public let attributes: [String: JSONValue]

    public init(
        recordID: Int64? = nil,
        timestamp: Date,
        projectID: String,
        level: LogLevel,
        severity: Int? = nil,
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        traceID: String? = nil,
        spanID: String? = nil,
        body: String,
        attributes: [String: JSONValue] = [:]
    ) {
        self.recordID = recordID
        self.timestamp = timestamp
        self.projectID = projectID
        self.level = level
        self.severity = severity ?? level.defaultSeverity
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.traceID = traceID
        self.spanID = spanID
        self.body = body
        self.attributes = attributes
    }
}

/// A single keyset-paginated page of structured logs returned by `GET /v1/logs`.
public struct LogPage: Sendable, Hashable {
    public let logs: [LogRecord]
    public let nextCursor: Int64?
    public let hasMore: Bool

    public init(
        logs: [LogRecord],
        nextCursor: Int64? = nil,
        hasMore: Bool
    ) {
        self.logs = logs
        self.nextCursor = nextCursor
        self.hasMore = hasMore
    }
}

/// Domain-level query specification for `GET /v1/logs`.
public struct LogQuery: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let search: String?
    public let levels: [LogLevel]
    public let service: String?
    public let serverID: String?
    public let environment: String?
    public let release: String?
    public let traceID: String?
    public let attributes: [String: String]
    public let limit: Int?
    public let cursor: Int64?

    public init(
        project: String? = nil,
        timeRange: TimeRange? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        service: String? = nil,
        serverID: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        traceID: String? = nil,
        attributes: [String: String] = [:],
        limit: Int? = nil,
        cursor: Int64? = nil
    ) {
        self.project = project
        self.timeRange = timeRange
        self.search = search
        self.levels = levels
        self.service = service
        self.serverID = serverID
        self.environment = environment
        self.release = release
        self.traceID = traceID
        self.attributes = attributes
        self.limit = limit
        self.cursor = cursor
    }
}
