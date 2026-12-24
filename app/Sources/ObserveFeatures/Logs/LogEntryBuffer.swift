// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Bounded newest-first log buffer with a maintained identity index and ordered insertion fast
/// paths.
///
/// Preserves the exact deduplication and ordering rules of ``LogEntry/mergeAndBound``:
/// - Server-persisted records deduplicate by their composite ``PersistedLogRecordID``
///   (`(utcPartitionDay, recordID)`), with later arrivals replacing earlier copies.
/// - Pre-persistence ID-less live SSE records retain distinct store-local identities (`live:<seq>`)
///   so identical messages sharing timestamp and body are never collapsed.
/// - Entries remain sorted newest-first by ``LogEntry/isOrderedBefore(_:_:)`` and bounded to
///   `maxCount`, returning the exact IDs evicted on each merge so callers can prune expansion state
///   incrementally without scanning the full buffer.
internal struct LogEntryBuffer: Sendable {
    internal struct MergeResult: Sendable, Equatable {
        internal let evictedIDs: [String]
        internal let didEvict: Bool
        internal let didChange: Bool

        internal static let unchanged = MergeResult(evictedIDs: [], didEvict: false, didChange: false)
    }

    internal let maxCount: Int
    internal private(set) var entries: [LogEntry] = []
    private var persistedIDs: Set<PersistedLogRecordID> = []
    private var idlessIDs: Set<String> = []

    internal init(maxCount: Int) {
        self.maxCount = max(1, maxCount)
    }

    internal var isEmpty: Bool {
        entries.isEmpty
    }

    internal var count: Int {
        entries.count
    }

    internal mutating func removeAll() {
        entries.removeAll()
        persistedIDs.removeAll()
        idlessIDs.removeAll()
    }

    @discardableResult
    internal mutating func replaceAll(with incoming: [LogEntry]) -> MergeResult {
        removeAll()
        return merge(incoming)
    }

    @discardableResult
    internal mutating func merge(_ incoming: [LogEntry]) -> MergeResult {
        guard !incoming.isEmpty else {
            return .unchanged
        }
        if incoming.count == 1 {
            return mergeSingle(incoming[0])
        }
        return mergeBatch(incoming)
    }

    /// Returns `true` when `entryID` is currently retained in the buffer in O(1) time.
    internal func contains(entryID: String) -> Bool {
        if idlessIDs.contains(entryID) {
            return true
        }
        guard let colonIndex = entryID.lastIndex(of: ":") else {
            return false
        }
        let dayPart = String(entryID[..<colonIndex])
        let idPart = entryID[entryID.index(after: colonIndex)...]
        guard let recordID = Int64(idPart) else {
            return false
        }
        return persistedIDs.contains(PersistedLogRecordID(utcPartitionDay: dayPart, recordID: recordID))
    }
}

extension LogEntryBuffer {
    private struct PreparedBatch {
        let entries: [LogEntry]
        let replacedPersistedIDs: Set<PersistedLogRecordID>
        let replacedIDlessIDs: Set<String>
    }

    private mutating func mergeSingle(_ entry: LogEntry) -> MergeResult {
        if containsIdentity(entry) {
            return replaceExisting(entry)
        }
        return insertNew(entry)
    }

    private mutating func replaceExisting(_ entry: LogEntry) -> MergeResult {
        let existingIndex: Int?
        if let persistedID = entry.persistedID {
            existingIndex = entries.firstIndex { $0.persistedID == persistedID }
        } else {
            existingIndex = entries.firstIndex { $0.persistedID == nil && $0.id == entry.id }
        }
        guard let existingIndex else {
            return insertNew(entry)
        }
        let fitsAfterPrevious =
            existingIndex == 0 || LogEntry.isOrderedBefore(entries[existingIndex - 1], entry)
        let fitsBeforeNext =
            existingIndex + 1 == entries.count || LogEntry.isOrderedBefore(entry, entries[existingIndex + 1])
        if fitsAfterPrevious && fitsBeforeNext {
            entries[existingIndex] = entry
            return MergeResult(evictedIDs: [], didEvict: false, didChange: true)
        }
        entries.remove(at: existingIndex)
        let targetIndex = insertionIndex(for: entry)
        entries.insert(entry, at: targetIndex)
        return MergeResult(evictedIDs: [], didEvict: false, didChange: true)
    }

    private mutating func insertNew(_ entry: LogEntry) -> MergeResult {
        if entries.isEmpty {
            entries.append(entry)
            recordIdentity(entry)
            return MergeResult(evictedIDs: [], didEvict: false, didChange: true)
        }
        if LogEntry.isOrderedBefore(entry, entries[0]) {
            let evicted = evictTailIfAtCapacity()
            entries.insert(entry, at: 0)
            recordIdentity(entry)
            return MergeResult(evictedIDs: evicted.ids, didEvict: evicted.didEvict, didChange: true)
        }
        if entries.count >= maxCount && !LogEntry.isOrderedBefore(entry, entries[entries.count - 1]) {
            return MergeResult(evictedIDs: [], didEvict: true, didChange: false)
        }
        let evicted = evictTailIfAtCapacity()
        let targetIndex = insertionIndex(for: entry)
        entries.insert(entry, at: targetIndex)
        recordIdentity(entry)
        return MergeResult(evictedIDs: evicted.ids, didEvict: evicted.didEvict, didChange: true)
    }

    private mutating func evictTailIfAtCapacity() -> (ids: [String], didEvict: Bool) {
        guard entries.count >= maxCount, let oldest = entries.popLast() else {
            return ([], false)
        }
        removeIdentity(oldest)
        return ([oldest.id], true)
    }

    private mutating func mergeBatch(_ incoming: [LogEntry]) -> MergeResult {
        let prepared = prepareIncomingBatch(incoming)
        guard !prepared.entries.isEmpty else {
            return .unchanged
        }
        if prepared.replacedPersistedIDs.isEmpty && prepared.replacedIDlessIDs.isEmpty {
            if entries.isEmpty {
                return applyInitialBatch(prepared.entries)
            }
            if LogEntry.isOrderedBefore(prepared.entries[prepared.entries.count - 1], entries[0]) {
                return prependNewerBatch(prepared.entries)
            }
            if LogEntry.isOrderedBefore(entries[entries.count - 1], prepared.entries[0]) {
                return appendOlderBatch(prepared.entries)
            }
        }
        return mergeSortedBatch(prepared)
    }

    private mutating func applyInitialBatch(_ sortedIncoming: [LogEntry]) -> MergeResult {
        let keepCount = min(sortedIncoming.count, maxCount)
        entries = Array(sortedIncoming.prefix(keepCount))
        for entry in entries {
            recordIdentity(entry)
        }
        return MergeResult(
            evictedIDs: [],
            didEvict: sortedIncoming.count > maxCount,
            didChange: !entries.isEmpty
        )
    }

    private mutating func prependNewerBatch(_ sortedIncoming: [LogEntry]) -> MergeResult {
        let keepIncoming = min(sortedIncoming.count, maxCount)
        let keepExisting = min(entries.count, maxCount - keepIncoming)
        let existingEvictCount = entries.count - keepExisting
        var evictedIDs: [String] = []
        if existingEvictCount > 0 {
            evictedIDs.reserveCapacity(existingEvictCount)
            for index in keepExisting..<entries.count {
                removeIdentity(entries[index])
                evictedIDs.append(entries[index].id)
            }
        }
        var merged: [LogEntry] = []
        merged.reserveCapacity(keepIncoming + keepExisting)
        merged.append(contentsOf: sortedIncoming.prefix(keepIncoming))
        merged.append(contentsOf: entries.prefix(keepExisting))
        for index in 0..<keepIncoming {
            recordIdentity(sortedIncoming[index])
        }
        entries = merged
        let didEvict = existingEvictCount > 0 || sortedIncoming.count > keepIncoming
        return MergeResult(evictedIDs: evictedIDs, didEvict: didEvict, didChange: true)
    }

    private mutating func appendOlderBatch(_ sortedIncoming: [LogEntry]) -> MergeResult {
        let remainingCapacity = maxCount - entries.count
        guard remainingCapacity > 0 else {
            return MergeResult(evictedIDs: [], didEvict: true, didChange: false)
        }
        let appendCount = min(sortedIncoming.count, remainingCapacity)
        entries.append(contentsOf: sortedIncoming.prefix(appendCount))
        for index in 0..<appendCount {
            recordIdentity(sortedIncoming[index])
        }
        return MergeResult(
            evictedIDs: [],
            didEvict: sortedIncoming.count > appendCount,
            didChange: appendCount > 0
        )
    }

    private mutating func mergeSortedBatch(_ prepared: PreparedBatch) -> MergeResult {
        let incoming = prepared.entries
        var merged: [LogEntry] = []
        merged.reserveCapacity(min(maxCount, entries.count + incoming.count))
        var existingIndex = 0
        var incomingIndex = 0

        while merged.count < maxCount {
            while existingIndex < entries.count && isReplaced(entries[existingIndex], in: prepared) {
                existingIndex += 1
            }
            let hasExisting = existingIndex < entries.count
            let hasIncoming = incomingIndex < incoming.count
            if !hasExisting && !hasIncoming {
                break
            }
            let pickIncoming =
                hasIncoming
                && (!hasExisting || LogEntry.isOrderedBefore(incoming[incomingIndex], entries[existingIndex]))
            if pickIncoming {
                let chosen = incoming[incomingIndex]
                merged.append(chosen)
                recordIdentity(chosen)
                incomingIndex += 1
            } else {
                merged.append(entries[existingIndex])
                existingIndex += 1
            }
        }

        let evicted = finalizeEvictions(
            prepared: prepared,
            existingIndex: existingIndex,
            incomingIndex: incomingIndex
        )
        entries = merged
        return MergeResult(evictedIDs: evicted.ids, didEvict: evicted.didEvict, didChange: true)
    }

    private mutating func finalizeEvictions(
        prepared: PreparedBatch,
        existingIndex startExisting: Int,
        incomingIndex startIncoming: Int
    ) -> (ids: [String], didEvict: Bool) {
        var evictedIDs: [String] = []
        var didEvict = false
        var existingIndex = startExisting
        var incomingIndex = startIncoming

        while existingIndex < entries.count {
            let leftover = entries[existingIndex]
            existingIndex += 1
            if !isReplaced(leftover, in: prepared) {
                removeIdentity(leftover)
                evictedIDs.append(leftover.id)
                didEvict = true
            }
        }
        while incomingIndex < prepared.entries.count {
            let dropped = prepared.entries[incomingIndex]
            incomingIndex += 1
            didEvict = true
            if isReplaced(dropped, in: prepared) {
                removeIdentity(dropped)
                evictedIDs.append(dropped.id)
            }
        }
        return (evictedIDs, didEvict)
    }

    private func prepareIncomingBatch(_ incoming: [LogEntry]) -> PreparedBatch {
        var unique: [LogEntry] = []
        unique.reserveCapacity(incoming.count)
        var persistedSlot: [PersistedLogRecordID: Int] = [:]
        var idlessSlot: [String: Int] = [:]
        var replacedPersistedIDs: Set<PersistedLogRecordID> = []
        var replacedIDlessIDs: Set<String> = []

        for entry in incoming {
            if let persistedID = entry.persistedID {
                if persistedIDs.contains(persistedID) {
                    replacedPersistedIDs.insert(persistedID)
                }
                if let slot = persistedSlot[persistedID] {
                    unique[slot] = entry
                } else {
                    persistedSlot[persistedID] = unique.count
                    unique.append(entry)
                }
            } else {
                if idlessIDs.contains(entry.id) {
                    replacedIDlessIDs.insert(entry.id)
                }
                if let slot = idlessSlot[entry.id] {
                    unique[slot] = entry
                } else {
                    idlessSlot[entry.id] = unique.count
                    unique.append(entry)
                }
            }
        }
        unique.sort(by: LogEntry.isOrderedBefore)
        return PreparedBatch(
            entries: unique,
            replacedPersistedIDs: replacedPersistedIDs,
            replacedIDlessIDs: replacedIDlessIDs
        )
    }

    private func insertionIndex(for entry: LogEntry) -> Int {
        var low = 0
        var high = entries.count
        while low < high {
            let mid = low + (high - low) / 2
            if LogEntry.isOrderedBefore(entries[mid], entry) {
                low = mid + 1
            } else {
                high = mid
            }
        }
        return low
    }

    private func containsIdentity(_ entry: LogEntry) -> Bool {
        if let persistedID = entry.persistedID {
            return persistedIDs.contains(persistedID)
        }
        return idlessIDs.contains(entry.id)
    }

    private func isReplaced(_ entry: LogEntry, in prepared: PreparedBatch) -> Bool {
        if let persistedID = entry.persistedID {
            return prepared.replacedPersistedIDs.contains(persistedID)
        }
        return prepared.replacedIDlessIDs.contains(entry.id)
    }

    private mutating func recordIdentity(_ entry: LogEntry) {
        if let persistedID = entry.persistedID {
            persistedIDs.insert(persistedID)
        } else {
            idlessIDs.insert(entry.id)
        }
    }

    private mutating func removeIdentity(_ entry: LogEntry) {
        if let persistedID = entry.persistedID {
            persistedIDs.remove(persistedID)
        } else {
            idlessIDs.remove(entry.id)
        }
    }
}
