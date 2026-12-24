// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Midnight Log Contract Decoding and Merging")
@MainActor
struct LogMidnightContractTests {
    @Test("LogTailStore retains both partition-local id=1 rows from live cross-midnight fixture")
    func retainsCrossMidnightFixtureRowsInSingleResponse() async throws {
        let fixture = try ObserveContractFixtures.populatedMidnightLogs()
        let fakeLogs = FakeLogService(response: .success(fixture))
        let tailChannel = fakeLogs.enqueueTailChannel()
        let nowDate = try #require(fixture.logs.first?.timestamp.addingTimeInterval(60))
        let store = LogTailStore(logService: fakeLogs, maxBufferCount: 10, now: { nowDate })
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 3 }

        #expect(store.entries.map(\.id) == ["2026-12-09:2", "2026-12-09:1", "2026-12-08:1"])
        #expect(
            store.entries.map(\.record.body) == [
                "midnight boundary day 2 row 2",
                "midnight boundary day 2 row 1",
                "midnight boundary day 1 row 1",
            ]
        )

        store.toggleExpanded(recordID: "2026-12-09:1")
        #expect(store.isExpanded(recordID: "2026-12-09:1"))
        #expect(!store.isExpanded(recordID: "2026-12-08:1"))
    }

    @Test("LogTailStore forwards server opaque cursor across midnight pages and deduplicates SSE repeats")
    func mergesPaginatedMidnightFixturesAndDeduplicatesSSE() async throws {
        let page1 = try ObserveContractFixtures.populatedMidnightLogsPage1()
        let page2 = try ObserveContractFixtures.populatedMidnightLogsPage2()
        let expectedCursor = try #require(page1.nextCursor)
        let nowDate = try #require(page1.logs.first?.timestamp.addingTimeInterval(60))

        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(page1))
        fakeLogs.enqueueResponse(.success(page2))
        let tailChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(logService: fakeLogs, maxBufferCount: 10, pageSize: 2, now: { nowDate })
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 && store.hasMoreHistory }

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { store.entries.count == 3 && !store.isLoadingMoreHistory }

        #expect(!store.hasMoreHistory)
        #expect(fakeLogs.recordedLogQueries.count == 2)
        #expect(fakeLogs.recordedLogQueries[1].cursor == expectedCursor)
        #expect(store.entries.map(\.id) == ["2026-12-09:2", "2026-12-09:1", "2026-12-08:1"])

        let repeated = try #require(page1.logs.last)
        tailChannel.yield(makeLiveCopy(of: repeated, body: "midnight boundary day 2 row 1 live"))
        await LogTailTestSupport.waitUntil {
            store.entries.contains { $0.record.body == "midnight boundary day 2 row 1 live" }
        }

        #expect(store.entries.count == 3)
        #expect(store.entries.map(\.id) == ["2026-12-09:2", "2026-12-09:1", "2026-12-08:1"])
        #expect(store.entries[2].record.body == "midnight boundary day 1 row 1")
    }

    @Test("DashboardLogStreamBuffer preserves both midnight rows and deduplicates exact persisted repeats")
    func dashboardBufferPreservesMidnightFixturesAndDeduplicates() throws {
        let page1 = try ObserveContractFixtures.populatedMidnightLogsPage1()
        let page2 = try ObserveContractFixtures.populatedMidnightLogsPage2()

        var buffer = DashboardLogStreamBuffer(maxCount: 10)
        for record in page1.logs {
            buffer.ingest(record)
        }
        for record in page2.logs {
            buffer.ingest(record)
        }
        let repeatDay2Row1 = try #require(page1.logs.last)
        buffer.ingest(repeatDay2Row1)

        #expect(buffer.entries.count == 3)
        #expect(buffer.entries.map(\.id) == ["2026-12-09:2", "2026-12-09:1", "2026-12-08:1"])
    }

    private func makeLiveCopy(of record: LogRecord, body: String) -> LogRecord {
        LogRecord(
            recordID: record.recordID,
            timestamp: record.timestamp,
            projectID: record.projectID,
            level: record.level,
            severity: record.severity,
            service: record.service,
            body: body,
            attributes: record.attributes
        )
    }
}
