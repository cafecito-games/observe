// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Buffered log row owned by ``LogTailStore`` with guaranteed-unique row identity.
///
/// Server-persisted records with a non-nil ``LogRecord/recordID`` share their numeric row ID for
/// deduplication across paginated and streamed overlaps, whereas pre-persistence ID-less live SSE
/// records receive a unique monotonic store-local identity so distinct rows sharing a timestamp
/// and body are never collapsed.
public struct LogEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let record: LogRecord
    internal let arrivalSequence: UInt64

    public init(id: String, record: LogRecord, arrivalSequence: UInt64 = 0) {
        self.id = id
        self.record = record
        self.arrivalSequence = arrivalSequence
    }

    internal static func make(record: LogRecord, arrivalSequence: UInt64) -> LogEntry {
        let entryID: String
        if let recordID = record.recordID {
            entryID = String(recordID)
        } else {
            entryID = "live:\(arrivalSequence)"
        }
        return LogEntry(id: entryID, record: record, arrivalSequence: arrivalSequence)
    }
}

/// Mutable filter state applied identically to both paginated `GET /v1/logs` reads and live
/// `GET /v1/logs/tail` SSE subscriptions.
public struct LogFilterState: Sendable, Hashable {
    public var queryText: String
    public var selectedLevels: Set<LogLevel>
    public var service: String
    public var environment: String
    public var attributes: [String: String]
    public var traceID: String?
    public var issueGroupID: String?
    public var timeRange: TimeRange

    public init(
        timeRange: TimeRange = .last15Minutes,
        queryText: String = "",
        selectedLevels: Set<LogLevel> = [],
        service: String = "",
        environment: String = "",
        attributes: [String: String] = [:],
        traceID: String? = nil,
        issueGroupID: String? = nil
    ) {
        self.timeRange = timeRange
        self.queryText = queryText
        self.selectedLevels = selectedLevels
        self.service = service
        self.environment = environment
        self.attributes = attributes
        self.traceID = Self.trimmedNonEmpty(traceID)
        self.issueGroupID = Self.trimmedNonEmpty(issueGroupID)
    }

    /// Initializes filter state directly from a navigation ``LogScope`` handed in by an alert,
    /// issue, or trace drill-down.
    public init(scope: LogScope) {
        self.init(
            timeRange: scope.timeRange,
            queryText: scope.query ?? "",
            selectedLevels: Set(scope.levels),
            service: scope.service ?? "",
            environment: scope.environment ?? "",
            attributes: scope.attributes,
            traceID: scope.traceID,
            issueGroupID: scope.issueGroupID
        )
    }

    /// Selected severity levels in deterministic canonical order.
    public var sortedLevels: [LogLevel] {
        LogLevel.allCases.filter { selectedLevels.contains($0) }
    }

    /// Sorted attribute filter pairs for deterministic rendering and query construction.
    public var sortedAttributes: [(key: String, value: String)] {
        attributes.keys.sorted().compactMap { key in
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty, let value = attributes[key] else {
                return nil
            }
            return (key: trimmedKey, value: value)
        }
    }

    /// `true` when any search text, level, service, environment, trace, issue, or attribute filter is set.
    public var hasActiveFilters: Bool {
        Self.trimmedNonEmpty(queryText) != nil
            || !selectedLevels.isEmpty
            || Self.trimmedNonEmpty(service) != nil
            || Self.trimmedNonEmpty(environment) != nil
            || !attributes.isEmpty
            || Self.trimmedNonEmpty(traceID) != nil
            || Self.trimmedNonEmpty(issueGroupID) != nil
    }

    /// Converts this filter state into an Observe Query API ``LogQuery``.
    public func toLogQuery(limit: Int? = nil, cursor: Int64? = nil) -> LogQuery {
        var normalizedAttributes: [String: String] = [:]
        for (rawKey, value) in attributes {
            let trimmedKey = rawKey.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedKey.isEmpty {
                normalizedAttributes[trimmedKey] = value
            }
        }

        return LogQuery(
            timeRange: timeRange,
            search: Self.trimmedNonEmpty(queryText),
            levels: sortedLevels,
            service: Self.trimmedNonEmpty(service),
            environment: Self.trimmedNonEmpty(environment),
            traceID: Self.trimmedNonEmpty(traceID),
            attributes: normalizedAttributes,
            limit: limit,
            cursor: cursor
        )
    }

    /// Indicates whether live SSE tailing is appropriate for this filter's time window at `now`.
    public func supportsLiveTail(now: Date = Date()) -> Bool {
        switch timeRange {
        case .relative:
            return true
        case .absolute(_, let end):
            return end >= now
        }
    }

    private static func trimmedNonEmpty(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}

/// Live SSE tail connection lifecycle state surfaced by ``LogTailStore``.
public enum LogTailStreamState: Sendable, Equatable {
    case idle
    case connecting
    case connected
    case reconnecting(attempt: Int, nextRetryDelay: TimeInterval)
    case stopped
    case failed(ObserveError)
}

/// Exponential backoff configuration governing automatic SSE tail reconnection after transient drops.
public struct LogTailReconnectPolicy: Sendable, Equatable {
    public let baseDelay: TimeInterval
    public let maxDelay: TimeInterval
    public let jitterFactor: Double
    public let maxAttempts: Int?

    /// Default policy: 1s base delay doubling up to 30s with 20% symmetric jitter and unlimited retries.
    public static let `default` = LogTailReconnectPolicy(
        baseDelay: 1.0,
        maxDelay: 30.0,
        jitterFactor: 0.2,
        maxAttempts: nil
    )

    public init(
        baseDelay: TimeInterval,
        maxDelay: TimeInterval,
        jitterFactor: Double = 0.2,
        maxAttempts: Int? = nil
    ) {
        self.baseDelay = max(0, baseDelay)
        self.maxDelay = max(self.baseDelay, maxDelay)
        self.jitterFactor = min(max(0, jitterFactor), 1)
        self.maxAttempts = maxAttempts.map { max(0, $0) }
    }

    /// Computes the delay before reconnect attempt `attempt` (1-based), honoring `retryAfter` when present.
    public func delay(
        forAttempt attempt: Int,
        retryAfter: TimeInterval? = nil,
        randomUnit: () -> Double = { Double.random(in: 0...1) }
    ) -> TimeInterval {
        if let retryAfter, retryAfter.isFinite, retryAfter >= 0 {
            return min(maxDelay, retryAfter)
        }
        let exponent = max(0, attempt - 1)
        let exponential = min(maxDelay, baseDelay * pow(2.0, Double(exponent)))
        let clampedUnit = min(max(0, randomUnit()), 1)
        let jitterOffset = (clampedUnit * 2.0 - 1.0) * exponential * jitterFactor
        return min(maxDelay, max(0, exponential + jitterOffset))
    }
}

/// Pure formatting and extraction helpers for rendering ``LogRecord`` rows and navigation links.
public enum LogRecordDisplayHelper: Sendable {
    private static let issueAttributeKeys: [String] = [
        "issue_group_id",
        "issue.group_id",
        "group_id",
        "issue_id",
        "sentry.issue_id",
    ]

    /// Compact three-letter severity badge label matching the Logs design.
    public static func shortLevelCode(for level: LogLevel) -> String {
        switch level {
        case .fatal:
            return "FTL"
        case .error:
            return "ERR"
        case .warn:
            return "WRN"
        case .info:
            return "INF"
        case .debug:
            return "DBG"
        case .trace:
            return "TRC"
        }
    }

    /// Abbreviates a trace identifier for inline links (for example, `"4f2a…c81"`).
    public static func abbreviatedTraceID(_ traceID: String) -> String {
        let trimmed = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count > 9 else {
            return trimmed
        }
        let prefix = trimmed.prefix(4)
        let suffix = trimmed.suffix(3)
        return "\(prefix)…\(suffix)"
    }

    /// Resolves an associated issue group identifier from the record's attributes or active scope.
    public static func resolvedIssueGroupID(
        for record: LogRecord,
        fallbackScopeIssueGroupID: String? = nil
    ) -> String? {
        for key in issueAttributeKeys {
            let rawValue = record.attributes[key]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines)
            if let value = rawValue, !value.isEmpty {
                return value
            }
        }
        let trimmedFallback = fallbackScopeIssueGroupID?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let fallback = trimmedFallback, !fallback.isEmpty {
            return fallback
        }
        return nil
    }

    /// Formats a log timestamp as compact monospaced `mm:ss.SSS` (or `HH:mm:ss.SSS` when needed).
    public static func compactTimestamp(
        _ date: Date,
        timeZone: TimeZone = .current,
        includeHours: Bool = false
    ) -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = timeZone
        formatter.dateFormat = includeHours ? "HH:mm:ss.SSS" : "mm:ss.SSS"
        return formatter.string(from: date)
    }

    /// Selects one concise non-internal structured attribute to preview inline beside the log body.
    public static func primaryInlineAttribute(for record: LogRecord) -> (key: String, value: String)? {
        let candidateKeys = record.attributes.keys.sorted().filter { key in
            !key.hasPrefix("sentry.") && key != "service" && key != "server_id" && key != "env"
        }
        for key in candidateKeys {
            if let rendered = record.attributes[key]?.displayString, !rendered.isEmpty {
                return (key: key, value: rendered)
            }
        }
        return nil
    }

    /// Returns all structured metadata and custom attributes for the expanded row attribute chips.
    public static func structuredAttributes(for record: LogRecord) -> [(key: String, value: String)] {
        var pairs: [String: String] = [:]
        if let service = record.service, !service.isEmpty {
            pairs["service"] = service
        }
        if let serverID = record.serverID, !serverID.isEmpty {
            pairs["server_id"] = serverID
        }
        if let environment = record.environment, !environment.isEmpty {
            pairs["environment"] = environment
        }
        if let release = record.release, !release.isEmpty {
            pairs["release"] = release
        }
        if let spanID = record.spanID, !spanID.isEmpty {
            pairs["span_id"] = spanID
        }
        for (key, value) in record.attributes {
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty else {
                continue
            }
            pairs[trimmedKey] = value.displayString
        }
        return pairs.keys.sorted().compactMap { key in
            guard let value = pairs[key] else {
                return nil
            }
            return (key: key, value: value)
        }
    }
}
