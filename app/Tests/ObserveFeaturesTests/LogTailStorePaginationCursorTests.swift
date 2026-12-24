// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("LogTailStore Opaque Cursor Pagination")
@MainActor
struct LogTailStorePaginationCursorTests {
    @Test("Forwards opaque string cursor verbatim across tied-timestamp history pages")
    func forwardsOpaqueCursorAcrossTiedTimestampPages() async {
        let opaqueCursor = "eyJ2IjoxLCJ0IjoxNzY1MjA3NTAwMDAwMDAwMDAwLCJpZCI6Mn0"
        let page1Records = [
            LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 0, body: "tied-3"),
            LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 0, body: "tied-2"),
        ]
        let page2Records = [
            LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 0, body: "tied-1")
        ]

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: page1Records, nextCursor: opaqueCursor, hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: page2Records, nextCursor: nil, hasMore: false)))

        let fixedStart = LogTailTestSupport.baseTimestamp.addingTimeInterval(-60)
        let fixedEnd = LogTailTestSupport.baseTimestamp.addingTimeInterval(60)
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(timeRange: .absolute(from: fixedStart, to: fixedEnd)),
            pageSize: 2,
            now: { fixedEnd }
        )
        defer { store.stop() }

        store.start()
        await LogTailTestSupport.waitUntil { store.records.count == 2 && store.hasMoreHistory }

        #expect(store.records.map(\.body) == ["tied-3", "tied-2"])
        #expect(fakeLogs.recordedLogQueries.count == 1)
        #expect(fakeLogs.recordedLogQueries[0].cursor == nil)

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.records.count == 3 && !store.isLoadingMoreHistory }

        #expect(store.records.map(\.body) == ["tied-3", "tied-2", "tied-1"])
        #expect(!store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries.count == 2)
        #expect(fakeLogs.recordedLogQueries[1].cursor == opaqueCursor)
    }
}
