// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Buffered log row owned by ``LogTailStore`` and ``DashboardLogStreamBuffer`` with
/// guaranteed-unique row identity.
///
/// Server-persisted records with a non-nil ``LogRecord/persistedID`` share their composite
/// ``PersistedLogRecordID`` (`(utcPartitionDay, recordID)`) for deduplication, rendering, and
/// expansion state across paginated and streamed overlaps, whereas pre-persistence ID-less live
/// SSE records receive a unique monotonic store-local identity so distinct rows sharing a
/// timestamp and body are never collapsed.
public struct LogEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let record: LogRecord
    /// Shared persisted identity for server-persisted records, or `nil` for ID-less live rows.
    ///
    /// Cached once at construction so repeated merge, sort, and deduplication passes avoid
    /// recomputing UTC calendar partition days.
    public let persistedID: PersistedLogRecordID?
    internal let arrivalSequence: UInt64

    public init(id: String, record: LogRecord, arrivalSequence: UInt64 = 0) {
        self.id = id
        self.record = record
        self.persistedID = record.persistedID
        self.arrivalSequence = arrivalSequence
    }

    private init(
        id: String,
        record: LogRecord,
        persistedID: PersistedLogRecordID?,
        arrivalSequence: UInt64
    ) {
        self.id = id
        self.record = record
        self.persistedID = persistedID
        self.arrivalSequence = arrivalSequence
    }

    internal static func make(record: LogRecord, arrivalSequence: UInt64) -> LogEntry {
        let persistedID = record.persistedID
        let entryID = persistedID?.description ?? "live:\(arrivalSequence)"
        return LogEntry(
            id: entryID,
            record: record,
            persistedID: persistedID,
            arrivalSequence: arrivalSequence
        )
    }

    /// Strict newest-first ordering shared across paginated, streamed, and batched merges.
    internal static func isOrderedBefore(_ lhs: LogEntry, _ rhs: LogEntry) -> Bool {
        if lhs.record.timestamp != rhs.record.timestamp {
            return lhs.record.timestamp > rhs.record.timestamp
        }
        switch (lhs.persistedID, rhs.persistedID) {
        case (let leftID?, let rightID?) where leftID != rightID:
            return leftID > rightID
        default:
            if lhs.arrivalSequence != rhs.arrivalSequence {
                return lhs.arrivalSequence > rhs.arrivalSequence
            }
            return lhs.id > rhs.id
        }
    }

    /// Merges incoming entries with existing entries, deduplicating persisted records by their
    /// shared ``PersistedLogRecordID`` while preserving all distinct ID-less live entries,
    /// maintaining newest-first order, and evicting the oldest entries beyond `maxCount`.
    internal static func mergeAndBound(
        existing: [LogEntry],
        incoming: [LogEntry],
        maxCount: Int
    ) -> (entries: [LogEntry], evicted: Bool) {
        let clampedLimit = max(1, maxCount)
        var persistedByID: [PersistedLogRecordID: LogEntry] = [:]
        var idlessByEntryID: [String: LogEntry] = [:]
        persistedByID.reserveCapacity(existing.count + incoming.count)

        for entry in existing {
            if let persistedID = entry.persistedID {
                persistedByID[persistedID] = entry
            } else {
                idlessByEntryID[entry.id] = entry
            }
        }
        for entry in incoming {
            if let persistedID = entry.persistedID {
                persistedByID[persistedID] = entry
            } else {
                idlessByEntryID[entry.id] = entry
            }
        }

        var sorted: [LogEntry] = []
        sorted.reserveCapacity(persistedByID.count + idlessByEntryID.count)
        sorted.append(contentsOf: persistedByID.values)
        sorted.append(contentsOf: idlessByEntryID.values)

        sorted.sort(by: isOrderedBefore)

        let evicted = sorted.count > clampedLimit
        if evicted {
            sorted.removeLast(sorted.count - clampedLimit)
        }
        return (entries: sorted, evicted: evicted)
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
