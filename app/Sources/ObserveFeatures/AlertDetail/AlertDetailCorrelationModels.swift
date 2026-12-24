// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// A single contiguous interval in the alert rule's state timeline across the active window.
public struct AlertStateTimelineSegment: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(status.rawValue)-\(start.timeIntervalSinceReferenceDate)-\(end.timeIntervalSinceReferenceDate)"
    }

    public let status: AlertStatus
    public let start: Date
    public let end: Date

    public var duration: TimeInterval {
        max(0, end.timeIntervalSince(start))
    }

    public init(status: AlertStatus, start: Date, end: Date) {
        self.status = status
        self.start = start
        self.end = end
    }
}

/// Contiguous `ok`, `pending`, and `firing` rule state timeline spanning the active alert window.
public struct AlertStateTimeline: Sendable, Hashable {
    public let windowStart: Date
    public let windowEnd: Date
    public let segments: [AlertStateTimelineSegment]

    public var totalDuration: TimeInterval {
        max(0, windowEnd.timeIntervalSince(windowStart))
    }

    public init(windowStart: Date, windowEnd: Date, segments: [AlertStateTimelineSegment]) {
        self.windowStart = windowStart
        self.windowEnd = windowEnd
        self.segments = segments
    }

    /// Total time spent in `status` across all segments in this window.
    public func duration(for status: AlertStatus) -> TimeInterval {
        segments
            .filter { $0.status == status }
            .reduce(0) { $0 + $1.duration }
    }

    /// Concise summary caption (for example, `"rule state · ok 46m · pending 5m · firing 9m"`).
    public func summaryCaption(locale: Locale = Locale(identifier: "en_US_POSIX")) -> String {
        var parts: [String] = ["rule state"]
        for status in [AlertStatus.ok, .pending, .firing] {
            let seconds = duration(for: status)
            if seconds > 0 {
                parts.append("\(status.rawValue) \(Self.formatDuration(seconds, locale: locale))")
            }
        }
        return parts.joined(separator: " · ")
    }

    /// Accessible description read by VoiceOver summarizing time spent in each rule state.
    public func accessibilitySummary(locale: Locale = Locale(identifier: "en_US_POSIX")) -> String {
        var parts: [String] = []
        for status in [AlertStatus.ok, .pending, .firing] {
            let seconds = duration(for: status)
            if seconds > 0 {
                parts.append("\(status.rawValue) for \(Self.formatDuration(seconds, locale: locale))")
            }
        }
        return parts.isEmpty ? "No state history in window" : parts.joined(separator: ", ")
    }

    private static func formatDuration(_ seconds: TimeInterval, locale: Locale) -> String {
        let clamped = max(0, seconds)
        if clamped < 60 {
            return "\(Int(clamped.rounded()))s"
        }
        return ObserveDurationFormatter.format(seconds: clamped, locale: locale)
    }
}

/// Correlated logs summary for the active alert window paired with the exact drill-down ``LogScope``.
public struct AlertCorrelatedLogs: Sendable, Hashable {
    public let matchedCount: Int
    public let hasMore: Bool
    public let scope: LogScope
    public let levelsFilteredToErrors: Bool

    public init(
        matchedCount: Int,
        hasMore: Bool,
        scope: LogScope,
        levelsFilteredToErrors: Bool
    ) {
        self.matchedCount = matchedCount
        self.hasMore = hasMore
        self.scope = scope
        self.levelsFilteredToErrors = levelsFilteredToErrors
    }

    /// Primary row title (for example, `"87 error logs"`, `"100+ error logs"`, or `"No error logs"`).
    public var title: String {
        let noun = levelsFilteredToErrors ? "error log" : "matching log"
        if matchedCount == 0 {
            return levelsFilteredToErrors ? "No error logs" : "No matching logs"
        }
        let countLabel = hasMore ? "\(matchedCount)+" : "\(matchedCount)"
        let pluralSuffix = (matchedCount == 1 && !hasMore) ? "" : "s"
        return "\(countLabel) \(noun)\(pluralSuffix)"
    }

    /// Secondary row subtitle showing the service/scope and active window.
    public var subtitle: String {
        var parts: [String] = []
        if let service = scope.service, !service.isEmpty {
            parts.append(service)
        } else if let environment = scope.environment, !environment.isEmpty {
            parts.append(environment)
        } else {
            parts.append("all services")
        }
        parts.append(scope.timeRange.shortLabel)
        return parts.joined(separator: " · ")
    }
}

/// Slowest transaction/trace observed inside the active alert window.
public struct AlertCorrelatedTrace: Sendable, Hashable, Identifiable {
    public var id: String {
        traceID
    }

    public let traceID: String
    public let transactionName: String
    public let durationMilliseconds: Double
    public let spanCount: Int
    public let service: String?
    public let operation: String?
    public let isError: Bool
    public let timestamp: Date

    public init(
        traceID: String,
        transactionName: String,
        durationMilliseconds: Double,
        spanCount: Int,
        service: String? = nil,
        operation: String? = nil,
        isError: Bool = false,
        timestamp: Date
    ) {
        self.traceID = traceID
        self.transactionName = transactionName
        self.durationMilliseconds = durationMilliseconds
        self.spanCount = spanCount
        self.service = service
        self.operation = operation
        self.isError = isError
        self.timestamp = timestamp
    }

    public init(transaction: TransactionRecord) {
        self.init(
            traceID: transaction.traceID,
            transactionName: transaction.name,
            durationMilliseconds: transaction.durationMilliseconds,
            spanCount: max(transaction.spanCount, transaction.spans.count),
            service: transaction.service,
            operation: transaction.operation,
            isError: transaction.isError,
            timestamp: transaction.timestamp
        )
    }

    /// Formatted row title (for example, `"Slowest trace · 1.28s"`).
    public func title(locale: Locale = Locale(identifier: "en_US_POSIX")) -> String {
        let formattedDuration = ObserveDurationFormatter.format(
            milliseconds: durationMilliseconds,
            locale: locale
        )
        return "Slowest trace · \(formattedDuration)"
    }

    /// Formatted row subtitle (for example, `"POST /checkout · 9 spans"`).
    public var subtitle: String {
        var parts: [String] = [transactionName]
        if spanCount > 0 {
            let spanWord = spanCount == 1 ? "span" : "spans"
            parts.append("\(spanCount) \(spanWord)")
        } else if let service, !service.isEmpty {
            parts.append(service)
        }
        return parts.joined(separator: " · ")
    }
}
