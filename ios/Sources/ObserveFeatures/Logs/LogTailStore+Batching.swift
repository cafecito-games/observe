// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    private var pendingBatchCompactionThreshold: Int {
        max(2, maxBufferCount * 2)
    }

    internal func ingestLiveRecord(_ record: LogRecord, generation: UInt64) {
        let entry = makeEntry(from: record)
        if isPaused {
            pendingPausedEntries.append(entry)
            if pendingPausedEntries.count >= pendingBatchCompactionThreshold {
                let batch = pendingPausedEntries
                pendingPausedEntries.removeAll(keepingCapacity: true)
                if pausedEntryBuffer.merge(batch).didChange {
                    hasUnpublishedPausedChanges = true
                }
            }
        } else {
            pendingLiveEntries.append(entry)
            if pendingLiveEntries.count >= pendingBatchCompactionThreshold {
                let batch = pendingLiveEntries
                pendingLiveEntries.removeAll(keepingCapacity: true)
                if entryBuffer.merge(batch).didChange {
                    hasUnpublishedLiveChanges = true
                }
            }
        }

        if liveBatchInterval <= .zero {
            flushPendingLiveBatch(generation: generation)
        } else {
            scheduleLiveBatchFlush(generation: generation)
        }
    }

    private func scheduleLiveBatchFlush(generation: UInt64) {
        guard liveBatchFlushTask == nil else {
            return
        }
        liveBatchFlushToken &+= 1
        let token = liveBatchFlushToken
        let delay = liveBatchInterval
        let sleepClosure = liveBatchSleep

        liveBatchFlushTask = Task { [weak self] in
            do {
                try await sleepClosure(delay)
            } catch {
                return
            }
            guard let self,
                !Task.isCancelled,
                self.liveBatchFlushToken == token,
                self.sessionGeneration == generation
            else {
                return
            }
            self.liveBatchFlushTask = nil
            self.flushPendingLiveBatch(generation: generation)
        }
    }

    internal func cancelLiveBatchFlushTask() {
        liveBatchFlushToken &+= 1
        liveBatchFlushTask?.cancel()
        liveBatchFlushTask = nil
    }

    internal func discardPendingLiveBatch(restoreBuffers: Bool = true) {
        cancelLiveBatchFlushTask()
        pendingLiveEntries.removeAll()
        pendingPausedEntries.removeAll()
        if hasUnpublishedLiveChanges {
            hasUnpublishedLiveChanges = false
            if restoreBuffers {
                entryBuffer.replaceAll(with: entries)
            }
        }
        if hasUnpublishedPausedChanges {
            hasUnpublishedPausedChanges = false
            if restoreBuffers {
                pausedEntryBuffer.replaceAll(with: pendingBufferedEntries)
            }
        }
    }

    internal func flushPendingLiveBatch(generation: UInt64) {
        guard generation == sessionGeneration else {
            return
        }
        flushStagedVisibleEntries()
        flushStagedPausedEntries()
    }

    private func flushStagedVisibleEntries() {
        var didChange = hasUnpublishedLiveChanges
        let hadCompactedChanges = hasUnpublishedLiveChanges
        hasUnpublishedLiveChanges = false
        var evictedIDs: [String] = []

        if !pendingLiveEntries.isEmpty {
            let batch = pendingLiveEntries
            pendingLiveEntries.removeAll(keepingCapacity: true)
            let result = entryBuffer.merge(batch)
            if result.didChange {
                didChange = true
                if !hadCompactedChanges {
                    evictedIDs = result.evictedIDs
                }
            }
        }
        if didChange {
            lastUpdatedAt = now()
            livePublishCount += 1
            applyVisibleBufferChanges(evictedIDs: hadCompactedChanges ? nil : evictedIDs)
        }
    }

    private func flushStagedPausedEntries() {
        var didChange = hasUnpublishedPausedChanges
        hasUnpublishedPausedChanges = false
        if !pendingPausedEntries.isEmpty {
            let batch = pendingPausedEntries
            pendingPausedEntries.removeAll(keepingCapacity: true)
            if pausedEntryBuffer.merge(batch).didChange {
                didChange = true
            }
        }
        if didChange {
            lastUpdatedAt = now()
            pendingBufferedEntries = pausedEntryBuffer.entries
        }
    }

    internal func flushPendingBufferedRecords() {
        cancelLiveBatchFlushTask()
        hasUnpublishedPausedChanges = false
        if !pendingPausedEntries.isEmpty {
            let batch = pendingPausedEntries
            pendingPausedEntries.removeAll()
            _ = pausedEntryBuffer.merge(batch)
        }
        guard !pausedEntryBuffer.isEmpty else {
            if !pendingBufferedEntries.isEmpty {
                pendingBufferedEntries.removeAll()
            }
            return
        }
        let pending = pausedEntryBuffer.entries
        pausedEntryBuffer.removeAll()
        pendingBufferedEntries.removeAll()
        let hadCompactedLiveChanges = hasUnpublishedLiveChanges
        let result = entryBuffer.merge(pending)
        if result.didChange || hadCompactedLiveChanges {
            hasUnpublishedLiveChanges = false
            lastUpdatedAt = now()
            applyVisibleBufferChanges(evictedIDs: hadCompactedLiveChanges ? nil : result.evictedIDs)
        }
    }

    internal func applyVisibleBufferChanges(evictedIDs: [String]?) {
        entries = entryBuffer.entries
        if !expandedRecordIDs.isEmpty {
            if let evictedIDs {
                for evictedID in evictedIDs {
                    expandedRecordIDs.remove(evictedID)
                }
            } else {
                expandedRecordIDs = expandedRecordIDs.filter { entryBuffer.contains(entryID: $0) }
            }
        }
        loadState = .loaded(records)
    }

    internal func makeEntry(from record: LogRecord) -> LogEntry {
        nextArrivalSequence &+= 1
        return LogEntry.make(record: record, arrivalSequence: nextArrivalSequence)
    }

    internal func makeEntries(from records: [LogRecord]) -> [LogEntry] {
        records.map { makeEntry(from: $0) }
    }
}
