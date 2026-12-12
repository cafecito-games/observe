// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("LogTailStore Persisted Identity Across UTC Days", .serialized)
@MainActor
struct LogTailStorePersistedIdentityTests {
    private static let dec08EndUTC = Date(timeIntervalSince1970: 1_796_774_399)  // 2026-12-08T23:59:59Z
    private static let dec09MidnightUTC = Date(timeIntervalSince1970: 1_796_774_400)  // 2026-12-09T00:00:00Z
    private static let dec08BeforeLocalMidnightPST = Date(timeIntervalSince1970: 1_796_716_799)  // 2026-12-08T07:59:59Z
    private static let dec08AtLocalMidnightPST = Date(timeIntervalSince1970: 1_796_716_800)  // 2026-12-08T08:00:00Z

    private static func makeRecord(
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

    private static func withDeviceTimeZone(
        _ timeZone: TimeZone,
        operation: @MainActor () async throws -> Void
    ) async throws {
        let previousDefault = NSTimeZone.default
        NSTimeZone.default = timeZone
        defer { NSTimeZone.default = previousDefault }
        try await operation()
    }

    @Test("Retains equal numeric IDs across UTC midnight in one response and keeps rows independently expandable")
    func retainsEqualNumericIDsAcrossMidnightInSingleResponse() async throws {
        let afterMidnight = Self.makeRecord(
            id: 1,
            timestamp: Self.dec09MidnightUTC,
            body: "day-2-row-1",
            attributes: ["day": .string("2026-12-09")]
        )
        let beforeMidnight = Self.makeRecord(
            id: 1,
            timestamp: Self.dec08EndUTC,
            body: "day-1-row-1",
            attributes: ["day": .string("2026-12-08")]
        )

        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [afterMidnight, beforeMidnight], nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { Self.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        #expect(store.entries.count == 2)
        #expect(store.entries.map(\.record.body) == ["day-2-row-1", "day-1-row-1"])
        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        #expect(store.entries.map(\.id) == store.records.map(\.id))

        let newerID = store.entries[0].id
        let olderID = store.entries[1].id

        store.toggleExpanded(recordID: newerID)
        #expect(store.isExpanded(recordID: newerID))
        #expect(!store.isExpanded(recordID: olderID))

        store.toggleExpanded(recordID: olderID)
        #expect(store.isExpanded(recordID: newerID))
        #expect(store.isExpanded(recordID: olderID))

        store.toggleExpanded(recordID: newerID)
        #expect(!store.isExpanded(recordID: newerID))
        #expect(store.isExpanded(recordID: olderID))
    }

    @Test("Retains equal numeric IDs across UTC midnight across paginated pages and preserves expansion state")
    func retainsEqualNumericIDsAcrossMidnightAcrossPages() async throws {
        let pageOneRecord = Self.makeRecord(
            id: 1,
            timestamp: Self.dec09MidnightUTC,
            body: "page-1-day-2"
        )
        let pageTwoRecord = Self.makeRecord(
            id: 1,
            timestamp: Self.dec08EndUTC,
            body: "page-2-day-1"
        )

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [pageOneRecord], nextCursor: 1, hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [pageTwoRecord], nextCursor: nil, hasMore: false)))
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            pageSize: 1,
            now: { Self.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        let pageOneEntryID = try #require(store.entries.first?.id)
        #expect(pageOneEntryID == "2026-12-09:1")
        store.toggleExpanded(recordID: pageOneEntryID)
        #expect(store.isExpanded(recordID: pageOneEntryID))

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 && !store.isLoadingMoreHistory }

        #expect(store.entries.map(\.record.body) == ["page-1-day-2", "page-2-day-1"])
        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])

        let pageTwoEntryID = store.entries[1].id
        #expect(store.isExpanded(recordID: pageOneEntryID))
        #expect(!store.isExpanded(recordID: pageTwoEntryID))

        store.toggleExpanded(recordID: pageTwoEntryID)
        #expect(store.isExpanded(recordID: pageOneEntryID))
        #expect(store.isExpanded(recordID: pageTwoEntryID))

        store.toggleExpanded(recordID: pageOneEntryID)
        #expect(!store.isExpanded(recordID: pageOneEntryID))
        #expect(store.isExpanded(recordID: pageTwoEntryID))
    }

    @Test("Keeps midnight-spanning equal IDs distinct and independently expandable in non-UTC device time zones")
    func retainsAndExpandsRowsIndependentlyInNonUTCDeviceTimeZones() async throws {
        // In both America/Los_Angeles (UTC-8) and Asia/Tokyo (UTC+9), 2026-12-08T23:59:59Z and
        // 2026-12-09T00:00:00Z share the same local calendar day (Dec 8 in PST, Dec 9 in JST).
        let timeZones = [
            try #require(TimeZone(identifier: "America/Los_Angeles")),
            try #require(TimeZone(identifier: "Asia/Tokyo")),
        ]

        for timeZone in timeZones {
            try await Self.withDeviceTimeZone(timeZone) {
                let dayTwoRecord = Self.makeRecord(
                    id: 1,
                    timestamp: Self.dec09MidnightUTC,
                    body: "after-utc-midnight"
                )
                let dayOneRecord = Self.makeRecord(
                    id: 1,
                    timestamp: Self.dec08EndUTC,
                    body: "before-utc-midnight"
                )

                // Single response under non-UTC device time zone.
                let singlePageLogs = FakeLogService(
                    response: .success(LogPage(logs: [dayTwoRecord, dayOneRecord], nextCursor: nil, hasMore: false))
                )
                let singleTail = singlePageLogs.enqueueTailChannel()
                let singleStore = LogTailStore(
                    logService: singlePageLogs,
                    maxBufferCount: 10,
                    now: { Self.dec09MidnightUTC.addingTimeInterval(60) }
                )
                defer { singleStore.stop() }

                singleStore.start()
                await singleTail.waitUntilConnected()
                await LogTailTestSupport.waitUntil { singleStore.entries.count == 2 }

                #expect(singleStore.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
                singleStore.toggleExpanded(recordID: singleStore.entries[0].id)
                #expect(singleStore.isExpanded(recordID: "2026-12-09:1"))
                #expect(!singleStore.isExpanded(recordID: "2026-12-08:1"))

                // Multi-page response under non-UTC device time zone.
                let pagedLogs = FakeLogService()
                pagedLogs.enqueueResponse(.success(LogPage(logs: [dayTwoRecord], nextCursor: 1, hasMore: true)))
                pagedLogs.enqueueResponse(.success(LogPage(logs: [dayOneRecord], nextCursor: nil, hasMore: false)))
                let pagedTail = pagedLogs.enqueueTailChannel()
                let pagedStore = LogTailStore(
                    logService: pagedLogs,
                    maxBufferCount: 10,
                    pageSize: 1,
                    now: { Self.dec09MidnightUTC.addingTimeInterval(60) }
                )
                defer { pagedStore.stop() }

                pagedStore.start()
                await pagedTail.waitUntilConnected()
                await LogTailTestSupport.waitUntil { pagedStore.entries.count == 1 }

                pagedStore.toggleExpanded(recordID: pagedStore.entries[0].id)
                pagedStore.loadOlderPage()
                await LogTailTestSupport.waitUntil { pagedStore.entries.count == 2 && !pagedStore.isLoadingMoreHistory }

                #expect(pagedStore.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
                #expect(pagedStore.isExpanded(recordID: "2026-12-09:1"))
                #expect(!pagedStore.isExpanded(recordID: "2026-12-08:1"))

                pagedStore.toggleExpanded(recordID: "2026-12-08:1")
                #expect(pagedStore.isExpanded(recordID: "2026-12-09:1"))
                #expect(pagedStore.isExpanded(recordID: "2026-12-08:1"))
            }
        }
    }

    @Test("Deduplicates repeated persisted rows across responses, pages, and SSE while preserving expansion")
    func deduplicatesRepeatedPersistedRowsAndPreservesExpansion() async throws {
        let original = Self.makeRecord(
            id: 7,
            timestamp: Self.dec08EndUTC,
            body: "persisted-copy"
        )
        let duplicateInSameResponse = Self.makeRecord(
            id: 7,
            timestamp: Self.dec08EndUTC,
            body: "persisted-copy"
        )
        let duplicateAcrossPages = Self.makeRecord(
            id: 7,
            timestamp: Self.dec08EndUTC,
            body: "persisted-copy-page-2"
        )
        let duplicateFromLiveTail = Self.makeRecord(
            id: 7,
            timestamp: Self.dec08EndUTC,
            body: "persisted-copy-live"
        )

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(
            .success(LogPage(logs: [original, duplicateInSameResponse], nextCursor: 7, hasMore: true))
        )
        fakeLogs.enqueueResponse(
            .success(LogPage(logs: [duplicateAcrossPages], nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { Self.dec08EndUTC.addingTimeInterval(30) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        #expect(store.entries.map(\.id) == ["2026-12-08:7"])
        store.toggleExpanded(recordID: "2026-12-08:7")
        #expect(store.isExpanded(recordID: "2026-12-08:7"))

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil {
            !store.isLoadingMoreHistory && store.entries.first?.record.body == "persisted-copy-page-2"
        }
        #expect(store.entries.count == 1)
        #expect(store.entries[0].id == "2026-12-08:7")
        #expect(store.isExpanded(recordID: "2026-12-08:7"))

        tailChannel.yield(duplicateFromLiveTail)
        await LogTailTestSupport.waitUntil { store.entries.first?.record.body == "persisted-copy-live" }
        #expect(store.entries.count == 1)
        #expect(store.entries[0].id == "2026-12-08:7")
        #expect(store.isExpanded(recordID: "2026-12-08:7"))
    }

    @Test("Deduplicates same UTC day row even when local time crosses midnight in a non-UTC time zone")
    func deduplicatesSameUTCDayAcrossLocalMidnight() async throws {
        let pacific = try #require(TimeZone(identifier: "America/Los_Angeles"))
        try await Self.withDeviceTimeZone(pacific) {
            let beforeLocalMidnight = Self.makeRecord(
                id: 5,
                timestamp: Self.dec08BeforeLocalMidnightPST,
                body: "same-utc-day-copy-1"
            )
            let afterLocalMidnight = Self.makeRecord(
                id: 5,
                timestamp: Self.dec08AtLocalMidnightPST,
                body: "same-utc-day-copy-2"
            )

            let fakeLogs = FakeLogService(
                response: .success(
                    LogPage(logs: [afterLocalMidnight, beforeLocalMidnight], nextCursor: nil, hasMore: false)
                )
            )
            let tailChannel = fakeLogs.enqueueTailChannel()
            let store = LogTailStore(
                logService: fakeLogs,
                maxBufferCount: 10,
                now: { Self.dec08AtLocalMidnightPST.addingTimeInterval(60) }
            )
            defer { store.stop() }

            store.start()
            await tailChannel.waitUntilConnected()
            await LogTailTestSupport.waitUntil { store.entries.count == 1 }

            #expect(store.entries.count == 1)
            #expect(store.entries[0].id == "2026-12-08:5")
        }
    }

    @Test("Keeps identical ID-less live records distinct with independent arrival identities and expansion")
    func keepsIdenticalIDLessLiveRecordsDistinct() async {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { Self.dec09MidnightUTC.addingTimeInterval(60) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()

        let identicalLiveRecord = Self.makeRecord(
            id: nil,
            timestamp: Self.dec09MidnightUTC,
            body: "identical-live-message",
            attributes: ["worker": .string("w-1")]
        )

        tailChannel.yield(identicalLiveRecord)
        tailChannel.yield(identicalLiveRecord)

        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        #expect(store.entries.count == 2)
        #expect(store.entries[0].record == store.entries[1].record)
        #expect(store.entries[0].id != store.entries[1].id)
        #expect(store.entries[0].id.hasPrefix("live:"))
        #expect(store.entries[1].id.hasPrefix("live:"))

        store.toggleExpanded(recordID: store.entries[0].id)
        #expect(store.isExpanded(recordID: store.entries[0].id))
        #expect(!store.isExpanded(recordID: store.entries[1].id))
    }

    @Test("Dashboard log_stream buffer retains equal numeric IDs across UTC midnight and deduplicates same-day copies")
    func dashboardLogStreamRetainsCrossMidnightIDsAndDeduplicatesSameDay() async throws {
        let pacific = try #require(TimeZone(identifier: "America/Los_Angeles"))
        try await Self.withDeviceTimeZone(pacific) {
            let services = FakeObserveServices()
            let channel = services.logs.enqueueTailChannel()
            let sleeper = DashboardSleepController()
            let pos = DashboardStoreTestBoards.pos()
            let board = DashboardStoreTestBoards.singleSectionBoard(
                id: "stream-utc-midnight",
                rows: [[DashboardWidget(position: pos, kind: .known(.logStream), limit: 10)]]
            )
            let store = await DashboardStoreTestBoards.makeStore(
                for: board,
                services: services,
                sleeper: sleeper
            )
            defer { store.onDisappear() }

            store.onAppear()
            await channel.waitUntilConnected()

            let dayOne = Self.makeRecord(id: 1, timestamp: Self.dec08EndUTC, body: "day-1-id-1")
            let dayTwo = Self.makeRecord(id: 1, timestamp: Self.dec09MidnightUTC, body: "day-2-id-1")
            let liveCopy = Self.makeRecord(id: nil, timestamp: Self.dec09MidnightUTC, body: "live-copy")
            let dayOneRepeat = Self.makeRecord(id: 1, timestamp: Self.dec08EndUTC, body: "day-1-id-1-updated")

            channel.yield(dayOne)
            channel.yield(dayTwo)
            channel.yield(liveCopy)
            channel.yield(liveCopy)
            channel.yield(dayOneRepeat)

            await DashboardRuntimeTestFixtures.waitUntil {
                let entries = DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)?.entries ?? []
                return entries.count == 4
                    && entries.first { $0.id == "2026-12-08:1" }?.record.body == "day-1-id-1-updated"
            }

            let snapshot = try #require(DashboardStoreTestBoards.streamSnapshot(in: store, at: pos))
            #expect(snapshot.entries.count == 4)
            #expect(Set(snapshot.entries.map(\.id)).count == 4)
            #expect(snapshot.entries.first { $0.id == "2026-12-08:1" }?.record.body == "day-1-id-1-updated")
            #expect(snapshot.entries.first { $0.id == "2026-12-09:1" }?.record.body == "day-2-id-1")

            let presentation = DashboardLogStreamPresentation.make(snapshot: snapshot, timeZone: pacific)
            let expanded = DashboardLogStreamPresentation.togglingExpanded(
                rowID: "2026-12-09:1",
                in: [],
                visibleRows: presentation.rows
            )
            #expect(expanded == ["2026-12-09:1"])
            #expect(!expanded.contains("2026-12-08:1"))
        }
    }
}
