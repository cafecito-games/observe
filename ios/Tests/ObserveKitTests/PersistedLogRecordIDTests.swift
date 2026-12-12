// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("PersistedLogRecordID and LogRecord Identity", .serialized)
struct PersistedLogRecordIDTests {
    private static let dec08EndUTC = Date(timeIntervalSince1970: 1_796_774_399)  // 2026-12-08T23:59:59Z
    private static let dec09MidnightUTC = Date(timeIntervalSince1970: 1_796_774_400)  // 2026-12-09T00:00:00Z
    private static let leapDayEndUTC = Date(timeIntervalSince1970: 1_709_251_199)  // 2024-02-29T23:59:59Z
    private static let march01UTC = Date(timeIntervalSince1970: 1_709_251_200)  // 2024-03-01T00:00:00Z
    private static let yearEndUTC = Date(timeIntervalSince1970: 1_798_761_599)  // 2026-12-31T23:59:59Z
    private static let newYearUTC = Date(timeIntervalSince1970: 1_798_761_600)  // 2027-01-01T00:00:00Z

    @Test("Derives distinct persisted identities across UTC midnight, leap day, and year boundaries")
    func derivesDistinctIdentitiesAcrossUTCBoundaries() {
        let beforeMidnight = LogRecord(
            recordID: 1,
            timestamp: Self.dec08EndUTC,
            projectID: "1",
            level: .info,
            body: "before-midnight"
        )
        let beforeMidnightSubsecond = LogRecord(
            recordID: 1,
            timestamp: Self.dec08EndUTC.addingTimeInterval(0.999),
            projectID: "1",
            level: .info,
            body: "before-midnight-ms"
        )
        let atMidnight = LogRecord(
            recordID: 1,
            timestamp: Self.dec09MidnightUTC,
            projectID: "1",
            level: .info,
            body: "at-midnight"
        )

        #expect(beforeMidnight.persistedID == PersistedLogRecordID(utcPartitionDay: "2026-12-08", recordID: 1))
        #expect(beforeMidnightSubsecond.persistedID == beforeMidnight.persistedID)
        #expect(atMidnight.persistedID == PersistedLogRecordID(utcPartitionDay: "2026-12-09", recordID: 1))
        #expect(beforeMidnight.id == "2026-12-08:1")
        #expect(atMidnight.id == "2026-12-09:1")
        #expect(beforeMidnight.id != atMidnight.id)

        #expect(PersistedLogRecordID.utcPartitionDay(for: Self.leapDayEndUTC) == "2024-02-29")
        #expect(PersistedLogRecordID.utcPartitionDay(for: Self.march01UTC) == "2024-03-01")
        #expect(PersistedLogRecordID.utcPartitionDay(for: Self.yearEndUTC) == "2026-12-31")
        #expect(PersistedLogRecordID.utcPartitionDay(for: Self.newYearUTC) == "2027-01-01")
    }

    @Test("Computes UTC partition day independently of non-UTC device time zones")
    func ignoresDeviceTimeZoneWhenDerivingUTCPartitionDay() throws {
        let timeZones = [
            try #require(TimeZone(identifier: "America/Los_Angeles")),
            try #require(TimeZone(identifier: "Asia/Tokyo")),
            try #require(TimeZone(secondsFromGMT: -11 * 3_600)),
            try #require(TimeZone(secondsFromGMT: 14 * 3_600)),
        ]

        let previousDefault = NSTimeZone.default
        defer { NSTimeZone.default = previousDefault }

        for timeZone in timeZones {
            NSTimeZone.default = timeZone

            let dayOne = LogRecord(
                recordID: 1,
                timestamp: Self.dec08EndUTC,
                projectID: "1",
                level: .error,
                body: "day-one"
            )
            let dayTwo = LogRecord(
                recordID: 1,
                timestamp: Self.dec09MidnightUTC,
                projectID: "1",
                level: .error,
                body: "day-two"
            )

            #expect(dayOne.persistedID == PersistedLogRecordID(utcPartitionDay: "2026-12-08", recordID: 1))
            #expect(dayTwo.persistedID == PersistedLogRecordID(utcPartitionDay: "2026-12-09", recordID: 1))
            #expect(dayOne.id == "2026-12-08:1")
            #expect(dayTwo.id == "2026-12-09:1")
        }
    }

    @Test("Orders persisted IDs by UTC partition day then numeric row ID and keeps ID-less records nil")
    func ordersPersistedIDsAndPreservesIDLessNil() {
        let olderDayHighID = PersistedLogRecordID(utcPartitionDay: "2026-12-08", recordID: 999)
        let newerDayLowID = PersistedLogRecordID(utcPartitionDay: "2026-12-09", recordID: 1)
        let newerDayHighID = PersistedLogRecordID(utcPartitionDay: "2026-12-09", recordID: 2)

        #expect(olderDayHighID < newerDayLowID)
        #expect(newerDayLowID < newerDayHighID)

        let idless = LogRecord(
            recordID: nil,
            timestamp: Self.dec09MidnightUTC,
            projectID: "1",
            level: .warn,
            body: "live-only"
        )
        #expect(idless.persistedID == nil)
        #expect(idless.id.contains("live-only"))
    }
}
