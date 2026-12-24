// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueDetailPresentation {
    /// Formats a trace identifier compactly for drill-down subtitles.
    public static func shortenedTraceID(_ traceID: String) -> String {
        guard traceID.count > 16 else {
            return traceID
        }
        return "\(traceID.prefix(8))…\(traceID.suffix(6))"
    }

    /// Builds drill-down link models from a resolved trace summary, omitting any row whose
    /// backing collection is empty. Returns `nil` when the trace has nothing to open.
    public static func traceLinks(
        from summary: IssueDetailTraceSummary,
        timeRange: TimeRange,
        groupID: String
    ) -> IssueDetailTraceLinks? {
        let trimmedTraceID = summary.traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTraceID.isEmpty, !summary.isEmpty else {
            return nil
        }

        let openTraceRow = makeOpenTraceRow(traceID: trimmedTraceID, summary: summary)
        let traceLogsRow = makeTraceLogsRow(summary: summary, timeRange: timeRange)

        guard openTraceRow != nil || traceLogsRow != nil else {
            return nil
        }

        return IssueDetailTraceLinks(
            traceID: trimmedTraceID,
            timeRange: timeRange,
            groupID: groupID,
            summary: summary,
            openTraceRow: openTraceRow,
            traceLogsRow: traceLogsRow
        )
    }

    private static func makeOpenTraceRow(
        traceID: String,
        summary: IssueDetailTraceSummary
    ) -> IssueDetailTraceLinkRow? {
        guard summary.hasTraceContent else {
            return nil
        }
        let shortID = shortenedTraceID(traceID)
        let subtitle: String
        if summary.spanCount > 0 {
            let spanNoun = summary.spanCount == 1 ? "span" : "spans"
            if summary.eventCount > 0 {
                let eventNoun = summary.eventCount == 1 ? "event" : "events"
                subtitle = "\(shortID) · \(summary.spanCount) \(spanNoun) · \(summary.eventCount) \(eventNoun)"
            } else {
                subtitle = "\(shortID) · \(summary.spanCount) \(spanNoun)"
            }
        } else if summary.transactionCount > 0 {
            let transactionNoun = summary.transactionCount == 1 ? "transaction" : "transactions"
            if summary.eventCount > 0 {
                let eventNoun = summary.eventCount == 1 ? "event" : "events"
                subtitle =
                    "\(shortID) · \(summary.transactionCount) \(transactionNoun) · \(summary.eventCount) \(eventNoun)"
            } else {
                subtitle = "\(shortID) · \(summary.transactionCount) \(transactionNoun)"
            }
        } else {
            let eventNoun = summary.eventCount == 1 ? "event" : "events"
            subtitle = "\(shortID) · \(summary.eventCount) correlated \(eventNoun), no spans"
        }
        return IssueDetailTraceLinkRow(title: "Open trace", subtitle: subtitle)
    }

    private static func makeTraceLogsRow(
        summary: IssueDetailTraceSummary,
        timeRange: TimeRange
    ) -> IssueDetailTraceLinkRow? {
        guard summary.hasLogs else {
            return nil
        }
        let logNoun = summary.logCount == 1 ? "log" : "logs"
        let windowLabel = IssuePresentation.timeRangeChipLabel(for: timeRange)
        return IssueDetailTraceLinkRow(
            title: "Logs for this trace",
            subtitle: "\(summary.logCount) \(logNoun) · \(windowLabel)"
        )
    }
}
