// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Bounded newest-first log stream buffer matching ``LogTailStore`` deduplication and eviction
/// semantics without embedding ``LogTailStore``.
///
/// Records carrying a server-assigned ``LogRecord/persistedID`` deduplicate by their composite
/// `(utcPartitionDay, recordID)` identity across reconnects and overlaps, while ID-less
/// pre-persistence live SSE records retain distinct monotonic store-local identities so concurrent
/// identical messages are never collapsed.
internal struct DashboardLogStreamBuffer: Sendable {
    internal let maxCount: Int
    internal private(set) var entries: [LogEntry] = []
    internal private(set) var didEvictRecords: Bool = false
    internal private(set) var hasReceivedRecord: Bool = false
    private var nextArrivalSequence: UInt64 = 0

    internal init(maxCount: Int) {
        self.maxCount = max(1, maxCount)
    }

    internal mutating func ingest(_ record: LogRecord) {
        hasReceivedRecord = true
        nextArrivalSequence &+= 1
        let incoming = LogEntry.make(record: record, arrivalSequence: nextArrivalSequence)
        let merged = Self.mergeAndBound(
            existing: entries,
            incoming: [incoming],
            maxCount: maxCount
        )
        entries = merged.entries
        if merged.evicted {
            didEvictRecords = true
        }
    }

    internal static func mergeAndBound(
        existing: [LogEntry],
        incoming: [LogEntry],
        maxCount: Int
    ) -> (entries: [LogEntry], evicted: Bool) {
        LogEntry.mergeAndBound(existing: existing, incoming: incoming, maxCount: maxCount)
    }
}
