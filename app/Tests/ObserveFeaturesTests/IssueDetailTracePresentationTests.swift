// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("IssueDetailPresentation Trace Links Matrix")
struct IssueDetailTracePresentationTests {
    private static let longTraceID = "e2a853e5eeae4c9abee5e9b4cfd59301"

    @Test("Omits both rows for an empty trace summary or blank trace ID")
    func omitsEmptySummaryAndBlankTraceID() {
        let emptySummary = IssueDetailTraceSummary(
            traceID: Self.longTraceID,
            spanCount: 0,
            transactionCount: 0,
            logCount: 0,
            eventCount: 0
        )
        #expect(emptySummary.isEmpty)
        #expect(
            IssueDetailPresentation.traceLinks(from: emptySummary, timeRange: .last24Hours, groupID: "grp-1") == nil)

        let blankTraceIDSummary = IssueDetailTraceSummary(
            traceID: "   ",
            spanCount: 2,
            transactionCount: 1,
            logCount: 1,
            eventCount: 1
        )
        #expect(
            IssueDetailPresentation.traceLinks(from: blankTraceIDSummary, timeRange: .last24Hours, groupID: "grp-1")
                == nil
        )
    }

    @Test("Words events-only traces honestly and omits Logs for this trace")
    func eventsOnlyTraceCopy() throws {
        let singleSummary = IssueDetailTraceSummary(
            traceID: Self.longTraceID,
            spanCount: 0,
            transactionCount: 0,
            logCount: 0,
            eventCount: 1
        )
        let singleLinks = try #require(
            IssueDetailPresentation.traceLinks(from: singleSummary, timeRange: .last24Hours, groupID: "grp-1")
        )
        #expect(singleLinks.hasOpenTraceLink)
        #expect(!singleLinks.hasTraceLogsLink)
        #expect(singleLinks.openTraceRow?.title == "Open trace")
        #expect(singleLinks.openTraceRow?.subtitle == "e2a853e5…d59301 · 1 correlated event, no spans")
        #expect(singleLinks.traceLogsRow == nil)

        let pluralSummary = IssueDetailTraceSummary(
            traceID: Self.longTraceID,
            spanCount: 0,
            transactionCount: 0,
            logCount: 0,
            eventCount: 3
        )
        let pluralLinks = try #require(
            IssueDetailPresentation.traceLinks(from: pluralSummary, timeRange: .last24Hours, groupID: "grp-1")
        )
        #expect(pluralLinks.openTraceRow?.subtitle == "e2a853e5…d59301 · 3 correlated events, no spans")
        #expect(pluralLinks.traceLogsRow == nil)
    }

    @Test("Formats spans-only and spans+events+logs traces with counts")
    func spansAndCombinedTraceCopy() throws {
        let spansOnly = try #require(
            IssueDetailPresentation.traceLinks(
                from: IssueDetailTraceSummary(
                    traceID: Self.longTraceID,
                    spanCount: 4,
                    transactionCount: 1,
                    logCount: 0,
                    eventCount: 0
                ),
                timeRange: .last6Hours,
                groupID: "grp-1"
            )
        )
        #expect(spansOnly.openTraceRow?.subtitle == "e2a853e5…d59301 · 4 spans")
        #expect(spansOnly.traceLogsRow == nil)

        let combined = try #require(
            IssueDetailPresentation.traceLinks(
                from: IssueDetailTraceSummary(
                    traceID: Self.longTraceID,
                    spanCount: 1,
                    transactionCount: 1,
                    logCount: 2,
                    eventCount: 1
                ),
                timeRange: .last6Hours,
                groupID: "grp-1"
            )
        )
        #expect(combined.openTraceRow?.subtitle == "e2a853e5…d59301 · 1 span · 1 event")
        #expect(combined.traceLogsRow?.title == "Logs for this trace")
        #expect(combined.traceLogsRow?.subtitle == "2 logs · last 6h")
    }

    @Test("Formats events+logs and logs-only traces cleanly without truncating short trace IDs")
    func eventsAndLogsAndLogsOnlyCopy() throws {
        let eventsAndLogs = try #require(
            IssueDetailPresentation.traceLinks(
                from: IssueDetailTraceSummary(
                    traceID: "short-trace",
                    spanCount: 0,
                    transactionCount: 0,
                    logCount: 1,
                    eventCount: 2
                ),
                timeRange: .last1Hour,
                groupID: "grp-1"
            )
        )
        #expect(eventsAndLogs.openTraceRow?.subtitle == "short-trace · 2 correlated events, no spans")
        #expect(eventsAndLogs.traceLogsRow?.subtitle == "1 log · last 1h")

        let logsOnly = try #require(
            IssueDetailPresentation.traceLinks(
                from: IssueDetailTraceSummary(
                    traceID: Self.longTraceID,
                    spanCount: 0,
                    transactionCount: 0,
                    logCount: 5,
                    eventCount: 0
                ),
                timeRange: .last24Hours,
                groupID: "grp-1"
            )
        )
        #expect(!logsOnly.hasOpenTraceLink)
        #expect(logsOnly.openTraceRow == nil)
        #expect(logsOnly.hasTraceLogsLink)
        #expect(logsOnly.traceLogsRow?.subtitle == "5 logs · last 24h")
    }
}
