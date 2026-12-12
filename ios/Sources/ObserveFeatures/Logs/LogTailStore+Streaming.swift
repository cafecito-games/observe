// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    private enum TailAttemptOutcome {
        case cancelled
        case transientDisconnect(ObserveError?)
        case terminalFailure(ObserveError)
    }

    internal func performInitialLoad(
        historyQuery: LogQuery,
        tailQuery: LogQuery,
        shouldStartTail: Bool,
        generation: UInt64
    ) async {
        do {
            let page = try await logService.fetchLogs(historyQuery)
            guard generation == sessionGeneration, !Task.isCancelled else {
                return
            }

            let incomingEntries = makeEntries(from: page.logs)
            entryBuffer.replaceAll(with: incomingEntries)
            entries = entryBuffer.entries
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && entryBuffer.count < maxBufferCount
            lastUpdatedAt = now()
            loadState = .loaded(records)

            if shouldStartTail && permitsLiveTailExecution {
                isTailSuspendedForLifecycle = false
                startTailLoop(query: tailQuery, generation: generation)
            } else {
                isTailSuspendedForLifecycle = shouldStartTail
                streamState = .stopped
            }
        } catch {
            guard generation == sessionGeneration, !Task.isCancelled else {
                return
            }
            let observeError = Self.classifyError(error)
            if observeError == .cancelled {
                return
            }
            loadState = .failed(observeError)
            streamState = .failed(observeError)
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
        }
    }

    internal func performLoadMore(query: LogQuery, generation: UInt64) async {
        defer {
            if generation == sessionGeneration {
                isLoadingMoreHistory = false
            }
        }

        do {
            let page = try await logService.fetchLogs(query)
            guard generation == sessionGeneration, !Task.isCancelled else {
                return
            }

            let incomingEntries = makeEntries(from: page.logs)
            let result = entryBuffer.merge(incomingEntries)
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && entryBuffer.count < maxBufferCount
            if result.didChange {
                applyVisibleBufferChanges(evictedIDs: result.evictedIDs)
            }
        } catch {
            guard generation == sessionGeneration, !Task.isCancelled else {
                return
            }
            let observeError = Self.classifyError(error)
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
        }
    }

    internal func startTailLoop(query: LogQuery, generation: UInt64) {
        tailTask?.cancel()
        tailTask = Task { [weak self] in
            guard let self else {
                return
            }
            await self.runTailReconnectLoop(query: query, generation: generation)
        }
    }

    private func runTailReconnectLoop(query: LogQuery, generation: UInt64) async {
        var reconnectAttempt = 0

        while !Task.isCancelled && generation == sessionGeneration {
            let outcome = await consumeSingleTailAttempt(
                query: query,
                generation: generation,
                reconnectAttempt: &reconnectAttempt
            )

            switch outcome {
            case .cancelled:
                return
            case .terminalFailure(let error):
                streamState = .failed(error)
                if error.requiresReenrollment {
                    onReenrollmentRequired?(error)
                }
                return
            case .transientDisconnect(let error):
                reconnectAttempt += 1
                guard let delaySeconds = nextReconnectDelay(attempt: reconnectAttempt, failure: error) else {
                    let terminalError = error ?? .unreachable(message: "Log stream disconnected.")
                    streamState = .failed(terminalError)
                    return
                }
                streamState = .reconnecting(attempt: reconnectAttempt, nextRetryDelay: delaySeconds)
                do {
                    try await sleep(.seconds(delaySeconds))
                } catch {
                    return
                }
            }
        }
    }

    private func consumeSingleTailAttempt(
        query: LogQuery,
        generation: UInt64,
        reconnectAttempt: inout Int
    ) async -> TailAttemptOutcome {
        guard generation == sessionGeneration, !Task.isCancelled else {
            return .cancelled
        }
        streamState = .connected

        let stream = logService.tailLogs(query)
        do {
            for try await record in stream {
                guard generation == sessionGeneration, !Task.isCancelled else {
                    return .cancelled
                }
                if reconnectAttempt > 0 || streamState != .connected {
                    reconnectAttempt = 0
                    streamState = .connected
                }
                ingestLiveRecord(record, generation: generation)
            }
        } catch {
            guard generation == sessionGeneration, !Task.isCancelled else {
                return .cancelled
            }
            let classified = Self.classifyError(error)
            if classified == .cancelled {
                return .cancelled
            }
            cancelLiveBatchFlushTask()
            flushPendingLiveBatch(generation: generation)
            return classified.isRetryable ? .transientDisconnect(classified) : .terminalFailure(classified)
        }

        guard generation == sessionGeneration, !Task.isCancelled else {
            return .cancelled
        }
        cancelLiveBatchFlushTask()
        flushPendingLiveBatch(generation: generation)
        return .transientDisconnect(nil)
    }

    private func nextReconnectDelay(attempt: Int, failure: ObserveError?) -> TimeInterval? {
        if let maxAttempts = reconnectPolicy.maxAttempts, attempt > maxAttempts {
            return nil
        }
        let retryAfter: TimeInterval?
        if case .rateLimited(let headerDelay, _) = failure {
            retryAfter = headerDelay
        } else {
            retryAfter = nil
        }
        return reconnectPolicy.delay(
            forAttempt: attempt,
            retryAfter: retryAfter,
            randomUnit: randomUnit
        )
    }

    private var pendingBatchCompactionThreshold: Int {
        max(2, maxBufferCount * 2)
    }

    private func ingestLiveRecord(_ record: LogRecord, generation: UInt64) {
        let entry = makeEntry(from: record)
        if isPaused {
            pendingPausedEntries.append(entry)
            if pendingPausedEntries.count >= pendingBatchCompactionThreshold {
                pendingPausedEntries = LogEntryBuffer.compact(pendingPausedEntries, maxCount: maxBufferCount)
            }
        } else {
            pendingLiveEntries.append(entry)
            if pendingLiveEntries.count >= pendingBatchCompactionThreshold {
                pendingLiveEntries = LogEntryBuffer.compact(pendingLiveEntries, maxCount: maxBufferCount)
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

    internal func discardPendingLiveBatch() {
        cancelLiveBatchFlushTask()
        pendingLiveEntries.removeAll()
        pendingPausedEntries.removeAll()
    }

    internal func flushPendingLiveBatch(generation: UInt64) {
        guard generation == sessionGeneration else {
            return
        }
        if !pendingLiveEntries.isEmpty {
            let batch = pendingLiveEntries
            pendingLiveEntries.removeAll(keepingCapacity: true)
            let result = entryBuffer.merge(batch)
            if result.didChange {
                lastUpdatedAt = now()
                livePublishCount += 1
                applyVisibleBufferChanges(evictedIDs: result.evictedIDs)
            }
        }
        if !pendingPausedEntries.isEmpty {
            let batch = pendingPausedEntries
            pendingPausedEntries.removeAll(keepingCapacity: true)
            let result = pausedEntryBuffer.merge(batch)
            if result.didChange {
                lastUpdatedAt = now()
                pendingBufferedEntries = pausedEntryBuffer.entries
            }
        }
    }

    internal func flushPendingBufferedRecords() {
        cancelLiveBatchFlushTask()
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
        let result = entryBuffer.merge(pending)
        if result.didChange {
            lastUpdatedAt = now()
            applyVisibleBufferChanges(evictedIDs: result.evictedIDs)
        }
    }

    internal func applyVisibleBufferChanges(evictedIDs: [String]) {
        entries = entryBuffer.entries
        if !expandedRecordIDs.isEmpty && !evictedIDs.isEmpty {
            for evictedID in evictedIDs {
                expandedRecordIDs.remove(evictedID)
            }
        }
        loadState = .loaded(records)
    }

    private func makeEntry(from record: LogRecord) -> LogEntry {
        nextArrivalSequence &+= 1
        return LogEntry.make(record: record, arrivalSequence: nextArrivalSequence)
    }

    private func makeEntries(from records: [LogRecord]) -> [LogEntry] {
        records.map { makeEntry(from: $0) }
    }

    /// Merges incoming entries with existing entries, deduplicating persisted records by their
    /// shared ``PersistedLogRecordID`` (`(utcPartitionDay, recordID)`) while preserving all
    /// distinct ID-less live entries, maintaining newest-first order, and evicting the oldest
    /// entries beyond `maxCount`.
    internal static func mergeAndBound(
        existing: [LogEntry],
        incoming: [LogEntry],
        maxCount: Int
    ) -> [LogEntry] {
        LogEntry.mergeAndBound(existing: existing, incoming: incoming, maxCount: maxCount).entries
    }

    internal static func classifyError(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if error is CancellationError {
            return .cancelled
        }
        if let urlError = error as? URLError {
            if urlError.code == .cancelled {
                return .cancelled
            }
            return .unreachable(message: urlError.localizedDescription)
        }
        return .transport(message: error.localizedDescription)
    }
}
