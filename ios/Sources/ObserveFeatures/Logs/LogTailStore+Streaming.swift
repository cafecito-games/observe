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
            let hadCompactedLiveChanges = hasUnpublishedLiveChanges
            let result = entryBuffer.merge(incomingEntries)
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && entryBuffer.count < maxBufferCount
            if result.didChange || hadCompactedLiveChanges {
                hasUnpublishedLiveChanges = false
                applyVisibleBufferChanges(evictedIDs: hadCompactedLiveChanges ? nil : result.evictedIDs)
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
