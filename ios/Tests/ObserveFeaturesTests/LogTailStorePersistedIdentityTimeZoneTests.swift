// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("LogTailStore Persisted Identity in Non-UTC Device Time Zones", .serialized)
@MainActor
struct LogTailStorePersistedIdentityTimeZoneTests {
    @Test("Keeps midnight-spanning equal IDs distinct and independently expandable in non-UTC device time zones")
    func retainsAndExpandsRowsIndependentlyInNonUTCDeviceTimeZones() async throws {
        // In both America/Los_Angeles (UTC-8) and Asia/Tokyo (UTC+9), 2026-12-08T23:59:59Z and
        // 2026-12-09T00:00:00Z share the same local calendar day (Dec 8 in PST, Dec 9 in JST).
        let timeZones = [
            try #require(TimeZone(identifier: "America/Los_Angeles")),
            try #require(TimeZone(identifier: "Asia/Tokyo")),
        ]

        for timeZone in timeZones {
            try await LogPersistedIdentityFixtures.withDeviceTimeZone(timeZone) {
                await self.verifySingleResponseAcrossMidnight()
                await self.verifyPagedResponseAcrossMidnight()
            }
        }
    }

    @Test("Deduplicates same UTC day row even when local time crosses midnight in a non-UTC time zone")
    func deduplicatesSameUTCDayAcrossLocalMidnight() async throws {
        let pacific = try #require(TimeZone(identifier: "America/Los_Angeles"))
        try await LogPersistedIdentityFixtures.withDeviceTimeZone(pacific) {
            let beforeLocalMidnight = LogPersistedIdentityFixtures.makeRecord(
                id: 5,
                timestamp: LogPersistedIdentityFixtures.dec08BeforeLocalMidnightPST,
                body: "same-utc-day-copy-1"
            )
            let afterLocalMidnight = LogPersistedIdentityFixtures.makeRecord(
                id: 5,
                timestamp: LogPersistedIdentityFixtures.dec08AtLocalMidnightPST,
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
                now: { LogPersistedIdentityFixtures.dec08AtLocalMidnightPST.addingTimeInterval(60) }
            )
            defer { store.stop() }

            store.start()
            await tailChannel.waitUntilConnected()
            await LogTailTestSupport.waitUntil { store.entries.count == 1 }

            #expect(store.entries.map(\.id) == ["2026-12-08:5"])
        }
    }

    @Test("Dashboard log_stream buffer retains equal numeric IDs across UTC midnight and deduplicates same-day copies")
    func dashboardLogStreamRetainsCrossMidnightIDsAndDeduplicatesSameDay() async throws {
        let pacific = try #require(TimeZone(identifier: "America/Los_Angeles"))
        try await LogPersistedIdentityFixtures.withDeviceTimeZone(pacific) {
            let services = FakeObserveServices()
            let channel = services.logs.enqueueTailChannel()
            let pos = DashboardStoreTestBoards.pos()
            let board = DashboardStoreTestBoards.singleSectionBoard(
                id: "stream-utc-midnight",
                rows: [[DashboardWidget(position: pos, kind: .known(.logStream), limit: 10)]]
            )
            let store = await DashboardStoreTestBoards.makeStore(
                for: board,
                services: services,
                sleeper: DashboardSleepController()
            )
            defer { store.onDisappear() }

            store.onAppear()
            await channel.waitUntilConnected()

            self.yieldCrossMidnightStreamBatch(into: channel)
            await DashboardRuntimeTestFixtures.waitUntil {
                let entries = DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)?.entries ?? []
                return entries.count == 4
                    && entries.first { $0.id == "2026-12-08:1" }?.record.body == "day-1-id-1-updated"
            }

            let snapshot = try #require(DashboardStoreTestBoards.streamSnapshot(in: store, at: pos))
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
        }
    }

    private func verifySingleResponseAcrossMidnight() async {
        let dayTwo = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "after-utc-midnight"
        )
        let dayOne = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "before-utc-midnight"
        )
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [dayTwo, dayOne], nextCursor: nil, hasMore: false))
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

        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        store.toggleExpanded(recordID: "2026-12-09:1")
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(!store.isExpanded(recordID: "2026-12-08:1"))
    }

    private func verifyPagedResponseAcrossMidnight() async {
        let dayTwo = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "after-utc-midnight"
        )
        let dayOne = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "before-utc-midnight"
        )
        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [dayTwo], nextCursor: "cur-page-2", hasMore: true)))
        fakeLogs.enqueueResponse(.success(LogPage(logs: [dayOne], nextCursor: nil, hasMore: false)))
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

        store.toggleExpanded(recordID: "2026-12-09:1")
        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 && !store.isLoadingMoreHistory }

        #expect(store.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(!store.isExpanded(recordID: "2026-12-08:1"))
        store.toggleExpanded(recordID: "2026-12-08:1")
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(store.isExpanded(recordID: "2026-12-08:1"))
    }

    private func yieldCrossMidnightStreamBatch(into channel: FakeLogTailChannel) {
        let dayOne = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "day-1-id-1"
        )
        let dayTwo = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "day-2-id-1"
        )
        let liveCopy = LogPersistedIdentityFixtures.makeRecord(
            id: nil,
            timestamp: LogPersistedIdentityFixtures.dec09MidnightUTC,
            body: "live-copy"
        )
        let dayOneRepeat = LogPersistedIdentityFixtures.makeRecord(
            id: 1,
            timestamp: LogPersistedIdentityFixtures.dec08EndUTC,
            body: "day-1-id-1-updated"
        )
        channel.yield(dayOne)
        channel.yield(dayTwo)
        channel.yield(liveCopy)
        channel.yield(liveCopy)
        channel.yield(dayOneRepeat)
    }
}
