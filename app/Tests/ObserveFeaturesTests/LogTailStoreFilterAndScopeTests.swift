// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("LogTailStore Filters, Scope, Histogram, and Navigation")
@MainActor
struct LogTailStoreFilterAndScopeTests {
    @Test("Filter updates re-query fetchLogs and restart tailLogs with matching query and attributes")
    func filterUpdatesApplyToBothPaginatedAndTailQueries() async {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let firstChannel = fakeLogs.enqueueTailChannel()
        let secondChannel = fakeLogs.enqueueTailChannel()
        let thirdChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(timeRange: .last15Minutes)
        )
        defer { store.stop() }

        store.start()
        await firstChannel.waitUntilConnected()

        store.toggleLevel(.error)
        await secondChannel.waitUntilConnected()
        #expect(firstChannel.isTerminated)

        store.setAttribute(key: "region", value: "eu")
        await thirdChannel.waitUntilConnected()

        let lastHistoryQuery = fakeLogs.recordedLogQueries.last
        let lastTailQuery = fakeLogs.recordedTailQueries.last

        #expect(lastHistoryQuery?.levels == [.error])
        #expect(lastTailQuery?.levels == [.error])
        #expect(lastHistoryQuery?.attributes == ["region": "eu"])
        #expect(lastTailQuery?.attributes == ["region": "eu"])
        let expected15mDuration = TimeRange.last15Minutes.queryParameters().duration
        #expect(lastHistoryQuery?.timeRange?.queryParameters().duration == expected15mDuration)
        #expect(lastTailQuery?.timeRange == .last15Minutes)
    }

    @Test("Scoped entry from an alert applies exact window and filter without polluting root Logs tab state")
    func scopedEntryIsIsolatedFromTabState() async {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let tabChannel = fakeLogs.enqueueTailChannel()
        let scopedChannel = fakeLogs.enqueueTailChannel()

        let tabStore = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .last1Hour,
                queryText: "heartbeat",
                selectedLevels: [.info],
                service: "auth-service"
            ),
            isScoped: false
        )
        defer { tabStore.stop() }

        let alertScope = LogScope(
            timeRange: .last15Minutes,
            query: "timeout",
            levels: [.error, .warn],
            service: "checkout-api",
            environment: "production",
            attributes: ["db.pool": "exhausted", "region": "eu"],
            traceID: "4b249cf4dce705a954ec4af56d2cf106",
            issueGroupID: "grp_timeout_1"
        )
        let scopedStore = LogTailStore(logService: fakeLogs, scope: alertScope)
        defer { scopedStore.stop() }

        tabStore.start()
        await tabChannel.waitUntilConnected()

        scopedStore.start()
        await scopedChannel.waitUntilConnected()

        let scopedHistory = fakeLogs.recordedLogQueries.last
        let scopedTail = fakeLogs.recordedTailQueries.last
        #expect(scopedStore.isScoped)
        #expect(
            scopedHistory?.timeRange?.queryParameters().duration == TimeRange.last15Minutes.queryParameters().duration
        )
        #expect(scopedHistory?.search == "timeout")
        #expect(scopedHistory?.levels == [.warn, .error])
        #expect(scopedHistory?.service == "checkout-api")
        #expect(scopedHistory?.environment == "production")
        #expect(scopedHistory?.attributes == ["db.pool": "exhausted", "region": "eu"])
        #expect(scopedHistory?.traceID == "4b249cf4dce705a954ec4af56d2cf106")
        #expect(scopedTail?.attributes == ["db.pool": "exhausted", "region": "eu"])
        #expect(scopedTail?.traceID == "4b249cf4dce705a954ec4af56d2cf106")

        scopedStore.setService("payments-api")
        #expect(tabStore.filter.service == "auth-service")
        #expect(tabStore.filter.queryText == "heartbeat")
        #expect(tabStore.filter.timeRange == .last1Hour)
    }

    @Test("Closed historical absolute scope fetches paginated window without opening a live tail")
    func historicalAbsoluteScopeDoesNotOpenLiveTail() async {
        let historicalStart = LogTailTestSupport.baseTimestamp.addingTimeInterval(-3_600)
        let historicalEnd = LogTailTestSupport.baseTimestamp.addingTimeInterval(-1_800)
        let fakeLogs = FakeLogService(
            response: .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 9, offsetSeconds: -2_400, body: "historical-log")],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let scope = LogScope(
            timeRange: .absolute(from: historicalStart, to: historicalEnd),
            service: "checkout-api"
        )

        let store = LogTailStore(
            logService: fakeLogs,
            scope: scope,
            now: { LogTailTestSupport.baseTimestamp }
        )
        defer { store.stop() }

        store.start()
        await LogTailTestSupport.waitUntil { store.records.count == 1 }

        #expect(fakeLogs.fetchLogsCallCount == 1)
        #expect(fakeLogs.tailLogsCallCount == 0)
        #expect(store.streamState == .stopped)
    }

    @Test("Builds severity-colored volume histogram buckets across the active time range")
    func buildsSeverityColoredHistogram() {
        let now = LogTailTestSupport.baseTimestamp.addingTimeInterval(900)
        let records = [
            LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 50, level: .info),
            LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 450, level: .warn),
            LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 895, level: .warn),
            LogTailTestSupport.makeRecord(id: 4, offsetSeconds: 898, level: .error),
        ]

        let summary = LogVolumeHistogramBuilder.build(
            records: records,
            timeRange: .last15Minutes,
            now: now,
            bucketCount: 30
        )

        #expect(summary.buckets.count == 30)
        #expect(summary.totalCount == 4)
        #expect(summary.buckets[1].value == 1)
        #expect(summary.buckets[1].tone == .neutral)
        #expect(summary.buckets[15].value == 1)
        #expect(summary.buckets[15].tone == .severity(.warning))
        #expect(summary.buckets[29].value == 2)
        #expect(summary.buckets[29].tone == .severity(.critical))
        #expect(summary.summaryLine(timeRange: .last15Minutes).contains("4 matches in the last 15m"))
    }

    @Test("Row expansion helpers extract trace/issue links and router carries active TimeRange")
    func rowExpansionAndTraceIssueNavigationCarryTimeRange() {
        let record = LogTailTestSupport.makeRecord(
            id: 42,
            offsetSeconds: 10,
            level: .error,
            traceID: "4b249cf4dce705a954ec4af56d2cf106",
            attributes: [
                "issue_group_id": .string("grp_checkout_timeout"),
                "db.pool": .string("exhausted"),
            ]
        )

        #expect(
            LogRecordDisplayHelper.abbreviatedTraceID("4b249cf4dce705a954ec4af56d2cf106") == "4b24…106"
        )
        #expect(LogRecordDisplayHelper.resolvedIssueGroupID(for: record) == "grp_checkout_timeout")
        let structured = LogRecordDisplayHelper.structuredAttributes(for: record)
        #expect(structured.contains { $0.key == "db.pool" && $0.value == "exhausted" })
        #expect(structured.contains { $0.key == "service" && $0.value == "checkout-api" })

        let router = AppRouter(selectedTab: .logs)
        let activeWindow = TimeRange.last6Hours

        router.openTrace(traceID: record.traceID!, timeRange: activeWindow)
        #expect(router.selectedTab == .traces)
        #expect(
            router.tracesPath == [.traceDetail(traceID: "4b249cf4dce705a954ec4af56d2cf106", timeRange: .last6Hours)]
        )

        let issueID = LogRecordDisplayHelper.resolvedIssueGroupID(for: record)!
        router.openIssueDetail(groupID: issueID, timeRange: activeWindow)
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp_checkout_timeout", timeRange: .last6Hours)])
    }
}
