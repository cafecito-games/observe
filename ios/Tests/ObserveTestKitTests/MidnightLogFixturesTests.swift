// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Midnight Log Contract Fixtures")
struct MidnightLogFixturesTests {
    @Test("Cross-midnight fixture decodes distinct partition-local row IDs across UTC days")
    func decodeCrossMidnightSingleResponseFixture() throws {
        let page = try ObserveContractFixtures.populatedMidnightLogs()
        #expect(!page.hasMore)
        #expect(page.nextCursor == nil)
        #expect(page.logs.count == 3)

        #expect(page.logs.map(\.recordID) == [2, 1, 1])
        #expect(page.logs.map(\.id) == ["2026-12-09:2", "2026-12-09:1", "2026-12-08:1"])
        #expect(
            page.logs.map(\.body) == [
                "midnight boundary day 2 row 2",
                "midnight boundary day 2 row 1",
                "midnight boundary day 1 row 1",
            ]
        )
        #expect(page.logs[0].timestamp == page.logs[1].timestamp)
        #expect(page.logs[1].timestamp > page.logs[2].timestamp)
    }

    @Test("Cross-midnight paginated fixtures decode tied timestamps, opaque cursor, and reset row ID")
    func decodeCrossMidnightPaginatedFixtures() throws {
        let page1 = try ObserveContractFixtures.populatedMidnightLogsPage1()
        #expect(page1.hasMore)
        let cursor = try #require(page1.nextCursor)
        #expect(!cursor.isEmpty)
        #expect(Int64(cursor) == nil)
        #expect(page1.logs.map(\.recordID) == [2, 1])
        #expect(page1.logs.map(\.id) == ["2026-12-09:2", "2026-12-09:1"])

        let page2 = try ObserveContractFixtures.populatedMidnightLogsPage2()
        #expect(!page2.hasMore)
        #expect(page2.nextCursor == nil)
        #expect(page2.logs.map(\.recordID) == [1])
        #expect(page2.logs.map(\.id) == ["2026-12-08:1"])
    }
}
