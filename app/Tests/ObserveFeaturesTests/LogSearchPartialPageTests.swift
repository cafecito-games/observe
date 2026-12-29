// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Log Search Partial & Empty Pages")
@MainActor
struct LogSearchPartialPageTests {
    @Test("LogTailStore retains cursor across empty partial page and loads older matches on loadOlderPage")
    func emptyPartialPageAdvancesThroughLoadOlderPage() async {
        let cursor1 = "eyJ2IjoxLCJ0IjoxNzY1MjA3NTAwMDAwMDAwMDAwLCJpZCI6NTB9"
        let cursor2 = "eyJ2IjoxLCJ0IjoxNzY1MjA3NDAwMDAwMDAwMDAwLCJpZCI6MjV9"
        let olderMatch = LogTailTestSupport.makeRecord(id: 12, offsetSeconds: -120, body: "purple walrus dance")

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [], nextCursor: cursor1, hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [], nextCursor: cursor2, hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [olderMatch], nextCursor: nil, hasMore: false)))

        let fixedStart = LogTailTestSupport.baseTimestamp.addingTimeInterval(-3_600)
        let fixedEnd = LogTailTestSupport.baseTimestamp
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .absolute(from: fixedStart, to: fixedEnd),
                queryText: "purple walrus dance"
            ),
            pageSize: 20,
            now: { fixedEnd }
        )
        defer { store.stop() }

        store.start()
        await LogTailTestSupport.waitUntil { store.loadState.isLoaded }

        #expect(store.entries.isEmpty)
        #expect(store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries.count == 1)
        #expect(fakeLogs.recordedLogQueries[0].cursor == nil)

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { fakeLogs.recordedLogQueries.count == 2 && !store.isLoadingMoreHistory }

        #expect(store.entries.isEmpty)
        #expect(store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries[1].cursor == cursor1)

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.records.count == 1 && !store.isLoadingMoreHistory }

        #expect(store.records.map(\.body) == ["purple walrus dance"])
        #expect(!store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries.count == 3)
        #expect(fakeLogs.recordedLogQueries[2].cursor == cursor2)
    }

    @Test("Relative time windows pin absolute history bounds across loadOlderPage continuations")
    func relativeWindowPinsAbsoluteBoundsAcrossContinuations() async {
        let cursor1 = "eyJ2IjoxLCJ0IjoxNzY1MjA3NTAwMDAwMDAwMDAwLCJpZCI6NTB9"
        let match = LogTailTestSupport.makeRecord(id: 10, offsetSeconds: -897, body: "boundary match")

        let fakeLogs = FakeLogService()
        let tailChannel = fakeLogs.enqueueTailChannel()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [], nextCursor: cursor1, hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [match], nextCursor: nil, hasMore: false)))

        let initialNow = LogTailTestSupport.baseTimestamp
        let expectedRange = TimeRange.absolute(
            from: initialNow.addingTimeInterval(-900),
            to: initialNow
        )
        let clock = LogTailTestClock(initial: initialNow)
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .last15Minutes,
                queryText: "boundary"
            ),
            pageSize: 20,
            now: { clock.now }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.loadState.isLoaded }

        #expect(store.entries.isEmpty)
        #expect(store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries.count == 1)
        #expect(fakeLogs.recordedLogQueries[0].timeRange == expectedRange)
        #expect(fakeLogs.recordedTailQueries.last?.timeRange == .last15Minutes)

        // Advance the clock past the start of the initial window before continuing.
        clock.advance(by: 10)
        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.records.count == 1 && !store.isLoadingMoreHistory }

        #expect(fakeLogs.recordedLogQueries.count == 2)
        #expect(fakeLogs.recordedLogQueries[1].cursor == cursor1)
        #expect(fakeLogs.recordedLogQueries[1].timeRange == expectedRange)
        #expect(store.records.map(\.body) == ["boundary match"])
    }

    @Test("LogsView empty state offers Search older logs when hasMoreHistory is true")
    func logsViewEmptyStatePresentationDistinguishesMoreHistory() {
        let partial = LogsView.emptyStatePresentation(
            hasActiveFilters: true,
            hasMoreHistory: true,
            isLoadingMoreHistory: false,
            serverDisplayName: "Prod"
        )
        #expect(partial.title == "No matches so far")
        #expect(partial.actionTitle == "Search older logs")
        #expect(partial.action == .loadOlderPage)
        #expect(!partial.isLoadingMore)

        let loadingMore = LogsView.emptyStatePresentation(
            hasActiveFilters: true,
            hasMoreHistory: true,
            isLoadingMoreHistory: true,
            serverDisplayName: "Prod"
        )
        #expect(loadingMore.isLoadingMore)
        #expect(loadingMore.action == .loadOlderPage)

        let exhaustedFiltered = LogsView.emptyStatePresentation(
            hasActiveFilters: true,
            hasMoreHistory: false,
            isLoadingMoreHistory: false,
            serverDisplayName: "Prod"
        )
        #expect(exhaustedFiltered.title == "No matching logs")
        #expect(exhaustedFiltered.action == .clearFilters)

        let exhaustedUnfiltered = LogsView.emptyStatePresentation(
            hasActiveFilters: false,
            hasMoreHistory: false,
            isLoadingMoreHistory: false,
            serverDisplayName: "Prod"
        )
        #expect(exhaustedUnfiltered.title == "No logs in this window")
        #expect(exhaustedUnfiltered.action == nil)
    }

    @Test("Widget truncation message refuses incomplete pages without claiming more logs matched")
    func widgetTruncatedLogPageWording() {
        let emptyPartial = LogPage(logs: [], nextCursor: "cur-1", hasMore: true)
        let emptyMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: emptyPartial)
        #expect(emptyMessage != nil)
        #expect(emptyMessage?.contains("Matched more logs") == false)
        #expect(emptyMessage?.contains("no matches so far") == true)

        let record = LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 0, body: "match")
        let nonEmptyPartial = LogPage(logs: [record], nextCursor: "cur-2", hasMore: true)
        let nonEmptyMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: nonEmptyPartial)
        #expect(nonEmptyMessage != nil)
        #expect(nonEmptyMessage?.contains("Matched more logs") == false)
        #expect(nonEmptyMessage?.contains("more history unsearched") == true)

        let complete = LogPage(logs: [record], nextCursor: nil, hasMore: false)
        #expect(MetricWidgetDataExtractor.truncatedLogPageMessage(for: complete) == nil)
    }

    @Test("log_volume builder reports incomplete search for empty and short budget-limited pages")
    func logVolumeEmptyPartialPageWording() {
        let presentation = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: [], nextCursor: "cur-1", hasMore: true),
            timeRange: .last1Hour,
            now: LogTailTestSupport.baseTimestamp
        )
        #expect(presentation.isEmpty)
        #expect(presentation.isTruncated)
        #expect(presentation.subtitle.contains("Search incomplete"))
        #expect(!presentation.subtitle.contains("0 logs in the last"))
        #expect(presentation.accessibilitySummary.contains("Search incomplete"))
        #expect(!presentation.accessibilitySummary.contains("No matching logs in this time range."))
    }
}
