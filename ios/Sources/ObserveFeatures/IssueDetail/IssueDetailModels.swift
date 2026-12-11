// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Presentation model for the Issue detail header block.
public struct IssueDetailHeaderModel: Sendable, Hashable {
    public let severity: ObserveSeverity
    public let eyebrowText: String
    public let headline: String
    public let subtitle: String?
    public let metadataLine: String?

    public init(
        severity: ObserveSeverity,
        eyebrowText: String,
        headline: String,
        subtitle: String?,
        metadataLine: String?
    ) {
        self.severity = severity
        self.eyebrowText = eyebrowText
        self.headline = headline
        self.subtitle = subtitle
        self.metadataLine = metadataLine
    }
}

/// Formatted total event count and first/last-seen timestamps displayed in the counts strip.
public struct IssueDetailCounts: Sendable, Hashable {
    public let totalEventsText: String
    public let firstSeenText: String
    public let lastSeenText: String

    public init(
        totalEventsText: String,
        firstSeenText: String,
        lastSeenText: String
    ) {
        self.totalEventsText = totalEventsText
        self.firstSeenText = firstSeenText
        self.lastSeenText = lastSeenText
    }
}

/// Key/value tag chip rendered for the latest event.
public struct IssueEventTagChip: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(key)=\(value)"
    }

    public let key: String
    public let value: String

    public init(key: String, value: String) {
        self.key = key
        self.value = value
    }
}

/// Non-truncating display model for a single stack frame line.
public struct IssueStackFrameDisplayModel: Sendable, Hashable, Identifiable {
    public let id: String
    public let functionText: String
    public let locationText: String?
    public let isInApp: Bool

    /// Full monospaced line rendered without truncation (`"at pg.query (db/pool.go:212)"`).
    public var renderedLine: String {
        if let locationText {
            return "at \(functionText) (\(locationText))"
        }
        return "at \(functionText)"
    }

    public init(
        id: String,
        functionText: String,
        locationText: String?,
        isInApp: Bool
    ) {
        self.id = id
        self.functionText = functionText
        self.locationText = locationText
        self.isInApp = isInApp
    }
}

/// Display model for an exception entry and its crash-site-first stack frames.
public struct IssueExceptionDisplayModel: Sendable, Hashable, Identifiable {
    public let id: String
    public let typeName: String?
    public let message: String?
    public let frames: [IssueStackFrameDisplayModel]

    /// Combined single-line exception header (`"TimeoutError: query exceeded 5s"`).
    public var headerLine: String {
        switch (typeName, message) {
        case (let typeName?, let message?):
            return "\(typeName): \(message)"
        case (let typeName?, nil):
            return typeName
        case (nil, let message?):
            return message
        case (nil, nil):
            return ""
        }
    }

    public init(
        id: String,
        typeName: String?,
        message: String?,
        frames: [IssueStackFrameDisplayModel]
    ) {
        self.id = id
        self.typeName = typeName
        self.message = message
        self.frames = frames
    }
}

/// Counts summarizing the resolved contents of a trace linked from an issue's latest event.
public struct IssueDetailTraceSummary: Sendable, Hashable {
    public let traceID: String
    public let spanCount: Int
    public let transactionCount: Int
    public let logCount: Int
    public let eventCount: Int

    public init(
        traceID: String,
        spanCount: Int,
        transactionCount: Int,
        logCount: Int,
        eventCount: Int
    ) {
        self.traceID = traceID
        self.spanCount = spanCount
        self.transactionCount = transactionCount
        self.logCount = logCount
        self.eventCount = eventCount
    }

    public init(traceID: String, bundle: TraceBundle) {
        let trimmedRequested = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedBundle = bundle.traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        self.traceID = trimmedRequested.isEmpty ? trimmedBundle : trimmedRequested
        self.spanCount = bundle.allSpans.count
        self.transactionCount = bundle.transactions.count
        self.logCount = bundle.logs.count
        self.eventCount = bundle.events.count
    }

    /// `true` when the trace holds no transactions/spans, logs, or correlated events.
    public var isEmpty: Bool {
        transactionCount == 0 && spanCount == 0 && logCount == 0 && eventCount == 0
    }

    /// `true` when the trace has at least one span, transaction, or correlated event to open.
    public var hasTraceContent: Bool {
        spanCount > 0 || transactionCount > 0 || eventCount > 0
    }

    /// `true` when the trace has at least one correlated log record.
    public var hasLogs: Bool {
        logCount > 0
    }
}

/// Resolution status for the latest event's correlated trace (`GET /v1/traces/{trace_id}`).
public enum IssueDetailTraceCorrelation: Sendable, Hashable {
    /// No trace correlation is active (unloaded, no trace ID on latest event, or no trace service).
    case none
    /// A trace lookup is currently in flight for the latest event's trace identifier.
    case loading(traceID: String)
    /// The trace resolved with at least one span/transaction, log, or correlated event.
    case resolved(IssueDetailTraceSummary)
    /// The trace was unknown (`404 Not Found`) or contained no spans, logs, or events.
    case empty(traceID: String)
    /// The trace lookup failed with a non-404 error; drill-downs stay hidden without failing the screen.
    case unavailable(traceID: String)

    public var isLoading: Bool {
        if case .loading = self {
            return true
        }
        return false
    }

    public var summary: IssueDetailTraceSummary? {
        if case .resolved(let summary) = self {
            return summary
        }
        return nil
    }

    public var resolvedTraceID: String? {
        summary?.traceID
    }
}

/// Presentation model for a single trace or trace-scoped log drill-down row.
public struct IssueDetailTraceLinkRow: Sendable, Hashable {
    public let title: String
    public let subtitle: String

    public init(title: String, subtitle: String) {
        self.title = title
        self.subtitle = subtitle
    }
}

/// Active drill-down targets derived from the latest event's resolved trace correlation and issue time window.
public struct IssueDetailTraceLinks: Sendable, Hashable {
    public let traceID: String
    public let timeRange: TimeRange
    public let logScope: LogScope
    public let summary: IssueDetailTraceSummary
    public let openTraceRow: IssueDetailTraceLinkRow?
    public let traceLogsRow: IssueDetailTraceLinkRow?

    public var hasOpenTraceLink: Bool {
        openTraceRow != nil
    }

    public var hasTraceLogsLink: Bool {
        traceLogsRow != nil
    }

    public init(
        traceID: String,
        timeRange: TimeRange,
        groupID: String,
        summary: IssueDetailTraceSummary,
        openTraceRow: IssueDetailTraceLinkRow?,
        traceLogsRow: IssueDetailTraceLinkRow?
    ) {
        self.traceID = traceID
        self.timeRange = timeRange
        self.logScope = LogScope(
            timeRange: timeRange,
            traceID: traceID,
            issueGroupID: groupID
        )
        self.summary = summary
        self.openTraceRow = openTraceRow
        self.traceLogsRow = traceLogsRow
    }
}
