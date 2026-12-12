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
    /// Server-assigned SQLite row identifier within its UTC daily partition when present.
    public let recordID: Int64?

    /// Shared persisted identity pairing UTC partition day and row ID when ``recordID`` is present.
    public var persistedID: PersistedLogRecordID? {
        guard let recordID else {
            return nil
        }
        return PersistedLogRecordID(timestamp: timestamp, recordID: recordID)
    }

    public var id: String {
        if let persistedID {
            return persistedID.description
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
    public let nextCursor: String?
    public let hasMore: Bool

    public init(
        logs: [LogRecord],
        nextCursor: String? = nil,
        hasMore: Bool
    ) {
        self.logs = logs
        self.nextCursor = nextCursor
        self.hasMore = hasMore
    }
}

/// Domain-level query specification for `GET /v1/logs`, `GET /v1/logs/facets`, and `GET /v1/logs/tail`.
///
/// Legacy exact dimension/attribute initializer parameters (`service`, `serverID`, `environment`,
/// `release`, `traceID`, `attributes`) are normalized into canonical ``LogPredicate`` equality
/// predicates so existing callers remain source-compatible while sharing one deterministic
/// predicate representation.
public struct LogQuery: Sendable, Hashable {
    public let project: String?
    public let timeRange: TimeRange?
    public let search: String?
    public let levels: [LogLevel]
    public let predicates: [LogPredicate]
    public let limit: Int?
    public let cursor: String?

    /// Exact literal `service` equality filter when present in ``predicates``.
    public var service: String? {
        exactValue(for: .promoted(.service))
    }

    /// Exact literal `server_id` equality filter when present in ``predicates``.
    public var serverID: String? {
        exactValue(for: .promoted(.serverID))
    }

    /// Exact literal `environment` equality filter when present in ``predicates``.
    public var environment: String? {
        exactValue(for: .promoted(.environment))
    }

    /// Exact literal `release` equality filter when present in ``predicates``.
    public var release: String? {
        exactValue(for: .promoted(.release))
    }

    /// Exact literal `trace_id` equality filter when present in ``predicates``.
    public var traceID: String? {
        exactValue(for: .promoted(.traceID))
    }

    /// Exact literal structured attribute equality filters extracted from ``predicates``.
    public var attributes: [String: String] {
        var result: [String: String] = [:]
        for predicate in predicates {
            if case .attribute(let key) = predicate.field, predicate.operator == .equals, let value = predicate.value {
                result[key] = value
            }
        }
        return result
    }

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
        predicates: [LogPredicate] = [],
        limit: Int? = nil,
        cursor: String? = nil
    ) {
        self.project = project
        self.timeRange = timeRange
        self.search = search
        self.levels = levels
        self.predicates = Self.normalizePredicates(
            legacy: LegacyExactFields(
                service: service,
                serverID: serverID,
                environment: environment,
                release: release,
                traceID: traceID,
                attributes: attributes
            ),
            explicitPredicates: predicates
        )
        self.limit = limit
        self.cursor = cursor
    }

    private struct LegacyExactFields {
        let service: String?
        let serverID: String?
        let environment: String?
        let release: String?
        let traceID: String?
        let attributes: [String: String]
    }

    private func exactValue(for field: LogPredicateField) -> String? {
        guard let predicate = predicates.first(where: { $0.field == field }), predicate.operator == .equals else {
            return nil
        }
        return predicate.value
    }

    private static func normalizePredicates(
        legacy: LegacyExactFields,
        explicitPredicates: [LogPredicate]
    ) -> [LogPredicate] {
        var normalized: [LogPredicate] = []
        normalized.reserveCapacity(explicitPredicates.count + legacy.attributes.count + 5)

        func appendLegacyPromoted(_ field: LogPromotedField, value: String?) {
            guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
                return
            }
            normalized.append(.equals(.promoted(field), trimmed))
        }

        appendLegacyPromoted(.service, value: legacy.service)
        appendLegacyPromoted(.serverID, value: legacy.serverID)
        appendLegacyPromoted(.environment, value: legacy.environment)
        appendLegacyPromoted(.release, value: legacy.release)
        appendLegacyPromoted(.traceID, value: legacy.traceID)

        for key in legacy.attributes.keys.sorted() {
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty, let value = legacy.attributes[key], !value.isEmpty else {
                continue
            }
            normalized.append(.equals(.attribute(trimmedKey), value))
        }

        // Preserve duplicate or conflicting fields across legacy and explicit predicates so
        // LogQueryEncoder.encodeValidated fails closed instead of silently dropping clauses.
        normalized.append(contentsOf: explicitPredicates)
        return normalized.sorted()
    }
}
