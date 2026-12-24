// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("LogEntryBuffer Ordering, Deduplication, and Eviction")
struct LogEntryBufferTests {
    private static let baseTimestamp = Date(timeIntervalSince1970: 1_765_207_500)

    private static func makeEntry(
        id: Int64?,
        offsetSeconds: TimeInterval,
        arrivalSequence: UInt64,
        body: String? = nil
    ) -> LogEntry {
        let record = LogRecord(
            recordID: id,
            timestamp: baseTimestamp.addingTimeInterval(offsetSeconds),
            projectID: "1",
            level: .error,
            service: "checkout-api",
            serverID: "lhr-api-1",
            environment: "production",
            release: "v2.18.0",
            body: body ?? "log-\(id.map(String.init) ?? "live")-\(arrivalSequence)"
        )
        return LogEntry.make(record: record, arrivalSequence: arrivalSequence)
    }

    @Test("Handles out-of-order single and batch arrivals while preserving newest-first order")
    func handlesOutOfOrderSingleAndBatchArrivals() {
        var buffer = LogEntryBuffer(maxCount: 5)
        let seed = [
            Self.makeEntry(id: 30, offsetSeconds: 30, arrivalSequence: 1),
            Self.makeEntry(id: 10, offsetSeconds: 10, arrivalSequence: 2),
        ]
        let seedResult = buffer.merge(seed)
        #expect(seedResult == LogEntryBuffer.MergeResult(evictedIDs: [], didEvict: false, didChange: true))
        #expect(buffer.entries.map(\.record.recordID) == [30, 10])

        let middleResult = buffer.merge([Self.makeEntry(id: 20, offsetSeconds: 20, arrivalSequence: 3)])
        #expect(middleResult == LogEntryBuffer.MergeResult(evictedIDs: [], didEvict: false, didChange: true))
        #expect(buffer.entries.map(\.record.recordID) == [30, 20, 10])

        let mixedBatch = [
            Self.makeEntry(id: 5, offsetSeconds: 5, arrivalSequence: 4),
            Self.makeEntry(id: 40, offsetSeconds: 40, arrivalSequence: 5),
            Self.makeEntry(id: 25, offsetSeconds: 25, arrivalSequence: 6),
        ]
        let batchResult = buffer.merge(mixedBatch)
        #expect(batchResult.didEvict == true)
        #expect(batchResult.didChange == true)
        #expect(batchResult.evictedIDs.isEmpty)
        #expect(buffer.entries.map(\.record.recordID) == [40, 30, 25, 20, 10])

        let tooOldResult = buffer.merge([Self.makeEntry(id: 1, offsetSeconds: 1, arrivalSequence: 7)])
        #expect(tooOldResult == LogEntryBuffer.MergeResult(evictedIDs: [], didEvict: true, didChange: false))
        #expect(buffer.entries.map(\.record.recordID) == [40, 30, 25, 20, 10])
    }

    @Test("Deduplicates persisted records in place, across reordered timestamps, and across UTC days")
    func deduplicatesPersistedRecordsAndRetainsCrossMidnightIDs() {
        let dayOneTimestamp = Date(timeIntervalSince1970: 1_796_774_399)
        let dayTwoTimestamp = Date(timeIntervalSince1970: 1_796_774_400)
        var buffer = LogEntryBuffer(maxCount: 4)

        let dayOne = LogEntry.make(
            record: LogRecord(
                recordID: 1,
                timestamp: dayOneTimestamp,
                projectID: "1",
                level: .error,
                service: "api",
                body: "day-1-v1"
            ),
            arrivalSequence: 1
        )
        let dayTwo = LogEntry.make(
            record: LogRecord(
                recordID: 1,
                timestamp: dayTwoTimestamp,
                projectID: "1",
                level: .error,
                service: "api",
                body: "day-2-v1"
            ),
            arrivalSequence: 2
        )
        _ = buffer.merge([dayOne, dayTwo])
        #expect(buffer.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])

        let dayOneUpdated = LogEntry.make(
            record: LogRecord(
                recordID: 1,
                timestamp: dayOneTimestamp,
                projectID: "1",
                level: .error,
                service: "api",
                body: "day-1-v2"
            ),
            arrivalSequence: 3
        )
        let replaceResult = buffer.merge([dayOneUpdated])
        #expect(replaceResult == LogEntryBuffer.MergeResult(evictedIDs: [], didEvict: false, didChange: true))
        #expect(buffer.entries.map(\.id) == ["2026-12-09:1", "2026-12-08:1"])
        #expect(buffer.entries.map(\.record.body) == ["day-2-v1", "day-1-v2"])
    }

    @Test("Preserves distinct ID-less live entries sharing timestamp and body without collapsing")
    func preservesDistinctIDLessLiveEntries() {
        var buffer = LogEntryBuffer(maxCount: 5)
        let first = Self.makeEntry(id: nil, offsetSeconds: 50, arrivalSequence: 1, body: "duplicate-body")
        let second = Self.makeEntry(id: nil, offsetSeconds: 50, arrivalSequence: 2, body: "duplicate-body")
        let third = Self.makeEntry(id: nil, offsetSeconds: 50, arrivalSequence: 3, body: "duplicate-body")

        _ = buffer.merge([first, second])
        _ = buffer.merge([third])

        #expect(buffer.entries.count == 3)
        #expect(buffer.entries.map(\.id) == ["live:3", "live:2", "live:1"])
    }

    @Test("Reports exact evicted IDs including when a replaced persisted record falls past capacity")
    func reportsExactEvictedIDsAtCapacity() {
        var buffer = LogEntryBuffer(maxCount: 2)
        let first = Self.makeEntry(id: 1, offsetSeconds: 10, arrivalSequence: 1)
        let second = Self.makeEntry(id: 2, offsetSeconds: 20, arrivalSequence: 2)
        _ = buffer.merge([first, second])

        let third = Self.makeEntry(id: 3, offsetSeconds: 30, arrivalSequence: 3)
        let singleEviction = buffer.merge([third])
        #expect(singleEviction == LogEntryBuffer.MergeResult(evictedIDs: [first.id], didEvict: true, didChange: true))
        #expect(buffer.entries.map(\.record.recordID) == [3, 2])

        let batchWithReplacedEviction = [
            Self.makeEntry(id: 2, offsetSeconds: 5, arrivalSequence: 4, body: "older-rewrite"),
            Self.makeEntry(id: 4, offsetSeconds: 40, arrivalSequence: 5),
        ]
        let batchResult = buffer.merge(batchWithReplacedEviction)
        #expect(batchResult.didEvict == true)
        #expect(batchResult.evictedIDs == [second.id])
        #expect(buffer.entries.map(\.record.recordID) == [4, 3])
    }

    @Test("Matches LogEntry.mergeAndBound identically on populated mixed stream and beats per-record baseline")
    func matchesReferenceMergeAndReducesPopulatedBufferMergeCost() {
        let limit = 1_000
        let initial = (1...limit).reversed().map { index in
            Self.makeEntry(id: Int64(index), offsetSeconds: Double(index) * 0.01, arrivalSequence: UInt64(index))
        }
        let arrivals = Self.makeMixedWorkload(count: 500, startingAt: limit)

        let clock = ContinuousClock()
        var referenceEntries = initial
        let baselineElapsed = clock.measure {
            for entry in arrivals {
                referenceEntries =
                    LogEntry.mergeAndBound(
                        existing: referenceEntries,
                        incoming: [entry],
                        maxCount: limit
                    ).entries
            }
        }

        var singleBuffer = LogEntryBuffer(maxCount: limit)
        _ = singleBuffer.merge(initial)
        for entry in arrivals {
            _ = singleBuffer.merge([entry])
        }
        #expect(singleBuffer.entries == referenceEntries)

        var batchedBuffer = LogEntryBuffer(maxCount: limit)
        _ = batchedBuffer.merge(initial)
        let batchedElapsed = clock.measure {
            var offset = 0
            while offset < arrivals.count {
                let end = min(offset + 25, arrivals.count)
                _ = batchedBuffer.merge(Array(arrivals[offset..<end]))
                offset = end
            }
        }

        #expect(batchedBuffer.entries == referenceEntries)
        #expect(batchedElapsed < baselineElapsed)
    }

    private static func makeMixedWorkload(count: Int, startingAt baseID: Int) -> [LogEntry] {
        (1...count).map { index in
            let seq = UInt64(baseID + index)
            if index % 20 == 0 {
                let duplicateID = Int64(baseID - (index % 50))
                return makeEntry(
                    id: duplicateID,
                    offsetSeconds: Double(duplicateID) * 0.01,
                    arrivalSequence: seq,
                    body: "dup-\(seq)"
                )
            }
            if index % 10 == 0 {
                return makeEntry(
                    id: nil,
                    offsetSeconds: Double(baseID + index) * 0.01,
                    arrivalSequence: seq,
                    body: "idless"
                )
            }
            if index % 7 == 0 {
                return makeEntry(
                    id: Int64(baseID + index),
                    offsetSeconds: Double(baseID + index - 25) * 0.01,
                    arrivalSequence: seq
                )
            }
            return makeEntry(
                id: Int64(baseID + index),
                offsetSeconds: Double(baseID + index) * 0.01,
                arrivalSequence: seq
            )
        }
    }
}
