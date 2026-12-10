// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Bounded newest-first log stream buffer matching ``LogTailStore`` deduplication and eviction
/// semantics without embedding ``LogTailStore``.
///
/// Records carrying a server-assigned ``LogRecord/recordID`` deduplicate by numeric ID across
/// reconnects and overlaps, while ID-less pre-persistence live SSE records retain distinct
/// monotonic store-local identities so concurrent identical messages are never collapsed.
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
        let clampedLimit = max(1, maxCount)
        var persistedByServerID: [Int64: LogEntry] = [:]
        var idlessByEntryID: [String: LogEntry] = [:]
        persistedByServerID.reserveCapacity(existing.count + incoming.count)

        for entry in existing {
            if let serverID = entry.record.recordID {
                persistedByServerID[serverID] = entry
            } else {
                idlessByEntryID[entry.id] = entry
            }
        }
        for entry in incoming {
            if let serverID = entry.record.recordID {
                persistedByServerID[serverID] = entry
            } else {
                idlessByEntryID[entry.id] = entry
            }
        }

        var sorted: [LogEntry] = []
        sorted.reserveCapacity(persistedByServerID.count + idlessByEntryID.count)
        sorted.append(contentsOf: persistedByServerID.values)
        sorted.append(contentsOf: idlessByEntryID.values)

        sorted.sort { lhs, rhs in
            if lhs.record.timestamp != rhs.record.timestamp {
                return lhs.record.timestamp > rhs.record.timestamp
            }
            switch (lhs.record.recordID, rhs.record.recordID) {
            case (let leftID?, let rightID?) where leftID != rightID:
                return leftID > rightID
            default:
                if lhs.arrivalSequence != rhs.arrivalSequence {
                    return lhs.arrivalSequence > rhs.arrivalSequence
                }
                return lhs.id > rhs.id
            }
        }

        let evicted = sorted.count > clampedLimit
        if evicted {
            sorted.removeLast(sorted.count - clampedLimit)
        }
        return (entries: sorted, evicted: evicted)
    }
}
