// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

internal enum LogPersistedIdentityFixtures {
    static let dec08EndUTC = Date(timeIntervalSince1970: 1_796_774_399)  // 2026-12-08T23:59:59Z
    static let dec09MidnightUTC = Date(timeIntervalSince1970: 1_796_774_400)  // 2026-12-09T00:00:00Z
    static let dec08BeforeLocalMidnightPST = Date(timeIntervalSince1970: 1_796_716_799)  // 2026-12-08T07:59:59Z
    static let dec08AtLocalMidnightPST = Date(timeIntervalSince1970: 1_796_716_800)  // 2026-12-08T08:00:00Z

    static func makeRecord(
        id: Int64?,
        timestamp: Date,
        body: String,
        attributes: [String: JSONValue] = [:]
    ) -> LogRecord {
        LogRecord(
            recordID: id,
            timestamp: timestamp,
            projectID: "1",
            level: .error,
            service: "checkout-api",
            serverID: "lhr-api-1",
            environment: "production",
            release: "v2.18.0",
            spanID: "span-midnight",
            body: body,
            attributes: attributes
        )
    }

    @MainActor
    static func withDeviceTimeZone(
        _ timeZone: TimeZone,
        operation: @MainActor () async throws -> Void
    ) async throws {
        let previousDefault = NSTimeZone.default
        NSTimeZone.default = timeZone
        defer { NSTimeZone.default = previousDefault }
        try await operation()
    }
}

@Suite("LogTailStore Persisted Identity Across UTC Days")
@MainActor
struct LogTailStorePersistedIdentityTests {
    @Test("Retains equal numeric IDs across UTC midnight in one response and keeps rows independently expandable")
    func retainsEqualNumericIDsAcrossMidnightInSingleResponse() async {
        let afterMidnight = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "day-2-row-1"
        )
        let beforeMidnight = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "day-1-row-1"
        )
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [afterMidnight, beforeMidnight], nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { LogPersistedIdentityFixtures.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        #expect(store.entries.map(\.record.body) == ["day-2-row-1", "day-1-row-1"])
        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        #expect(store.entries.map(\.id) == store.records.map(\.id))

        assertIndependentExpansion(in: store, firstID: "2026-12-09:1", secondID: "2026-12-08:1")
    }

    @Test("Retains equal numeric IDs across UTC midnight across paginated pages and preserves expansion state")
    func retainsEqualNumericIDsAcrossMidnightAcrossPages() async throws {
        let pageOneRecord = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "page-1-day-2"
        )
        let pageTwoRecord = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "page-2-day-1"
        )
        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [pageOneRecord], nextCursor: "cur-page-2", hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [pageTwoRecord], nextCursor: nil, hasMore: false)))
        let tailChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            pageSize: 1,
            now: { LogPersistedIdentityFixtures.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        let pageOneEntryID = try #require(store.entries.first?.id)
        #expect(pageOneEntryID == "2026-12-09:1")
        store.toggleExpanded(recordID: pageOneEntryID)

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 && !store.isLoadingMoreHistory }

        #expect(store.entries.map(\.record.body) == ["page-1-day-2", "page-2-day-1"])
        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(!store.isExpanded(recordID: "2026-12-08:1"))

        store.toggleExpanded(recordID: "2026-12-08:1")
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(store.isExpanded(recordID: "2026-12-08:1"))
    }

    @Test("Deduplicates repeated persisted rows across responses, pages, and SSE while preserving expansion")
    func deduplicatesRepeatedPersistedRowsAndPreservesExpansion() async {
        let timestamp = LogPersistedIdentityFixtures.dec08EndUTC
        let original = LogPersistedIdentityFixtures.makeRecord(id: 7, timestamp: timestamp, body: "persisted-copy")
        let samePageCopy = LogPersistedIdentityFixtures.makeRecord(id: 7, timestamp: timestamp, body: "persisted-copy")
        let pageTwoCopy = LogPersistedIdentityFixtures.makeRecord(
            id: 7,
            timestamp: timestamp,
            body: "persisted-copy-page-2"
        )
        let liveCopy = LogPersistedIdentityFixtures.makeRecord(
            id: 7,
            timestamp: timestamp,
            body: "persisted-copy-live"
        )

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(
            .success(LogPage(logs: [original, samePageCopy], nextCursor: "cur-page-2", hasMore: true))
        )
        fakeLogs.enqueueResponse(.success(LogPage(logs: [pageTwoCopy], nextCursor: nil, hasMore: false)))
        let tailChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(logService: fakeLogs, maxBufferCount: 10, now: { timestamp.addingTimeInterval(30) })
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        #expect(store.entries.map(\.id) == ["2026-12-08:7"])
        store.toggleExpanded(recordID: "2026-12-08:7")

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil {
            !store.isLoadingMoreHistory && store.entries.first?.record.body == "persisted-copy-page-2"
        }
        #expect(store.entries.map(\.id) == ["2026-12-08:7"])
        #expect(store.isExpanded(recordID: "2026-12-08:7"))

        tailChannel.yield(liveCopy)
        await LogTailTestSupport.waitUntil { store.entries.first?.record.body == "persisted-copy-live" }
        #expect(store.entries.map(\.id) == ["2026-12-08:7"])
        #expect(store.isExpanded(recordID: "2026-12-08:7"))
    }

    @Test("Keeps identical ID-less live records distinct with independent arrival identities and expansion")
    func keepsIdenticalIDLessLiveRecordsDistinct() async {
        let fakeLogs = FakeLogService(response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false)))
        let tailChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { LogPersistedIdentityFixtures.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()

        let identicalLiveRecord = LogPersistedIdentityFixtures.makeRecord(
            id: nil,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "identical-live-message",
            attributes: ["worker": .string("w-1")]
        )
        tailChannel.yield(identicalLiveRecord)
        tailChannel.yield(identicalLiveRecord)
        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        #expect(store.entries[0].record == store.entries[1].record)
        #expect(store.entries[0].id != store.entries[1].id)
        #expect(store.entries[0].id.hasPrefix("live:"))
        #expect(store.entries[1].id.hasPrefix("live:"))
        assertIndependentExpansion(in: store, firstID: store.entries[0].id, secondID: store.entries[1].id)
    }

    private func assertIndependentExpansion(in store: LogTailStore, firstID: String, secondID: String) {
        store.toggleExpanded(recordID: firstID)
        #expect(store.isExpanded(recordID: firstID))
        #expect(!store.isExpanded(recordID: secondID))

        store.toggleExpanded(recordID: secondID)
        #expect(store.isExpanded(recordID: firstID))
        #expect(store.isExpanded(recordID: secondID))

        store.toggleExpanded(recordID: firstID)
        #expect(!store.isExpanded(recordID: firstID))
        #expect(store.isExpanded(recordID: secondID))
    }
}
