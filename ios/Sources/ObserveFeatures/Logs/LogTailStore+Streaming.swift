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
            let merged = Self.mergeAndBound(existing: [], incoming: incomingEntries, maxCount: maxBufferCount)
            entries = merged
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && merged.count < maxBufferCount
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
            let merged = Self.mergeAndBound(existing: entries, incoming: incomingEntries, maxCount: maxBufferCount)
            entries = merged
            pruneExpandedIDs()
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && merged.count < maxBufferCount
            loadState = .loaded(records)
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
                ingestLiveRecord(record)
            }
        } catch {
            guard generation == sessionGeneration, !Task.isCancelled else {
                return .cancelled
            }
            let classified = Self.classifyError(error)
            if classified == .cancelled {
                return .cancelled
            }
            return classified.isRetryable ? .transientDisconnect(classified) : .terminalFailure(classified)
        }

        guard generation == sessionGeneration, !Task.isCancelled else {
            return .cancelled
        }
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

    private func ingestLiveRecord(_ record: LogRecord) {
        lastUpdatedAt = now()
        let entry = makeEntry(from: record)
        if isPaused {
            pendingBufferedEntries = Self.mergeAndBound(
                existing: pendingBufferedEntries,
                incoming: [entry],
                maxCount: maxBufferCount
            )
            return
        }

        entries = Self.mergeAndBound(
            existing: entries,
            incoming: [entry],
            maxCount: maxBufferCount
        )
        pruneExpandedIDs()
        loadState = .loaded(records)
    }

    internal func flushPendingBufferedRecords() {
        guard !pendingBufferedEntries.isEmpty else {
            return
        }
        let pending = pendingBufferedEntries
        pendingBufferedEntries.removeAll()
        entries = Self.mergeAndBound(
            existing: entries,
            incoming: pending,
            maxCount: maxBufferCount
        )
        pruneExpandedIDs()
        loadState = .loaded(records)
    }

    internal func pruneExpandedIDs() {
        guard !expandedRecordIDs.isEmpty else {
            return
        }
        let activeIDs = Set(entries.map(\.id))
        expandedRecordIDs.formIntersection(activeIDs)
    }

    private func makeEntry(from record: LogRecord) -> LogEntry {
        nextArrivalSequence &+= 1
        return LogEntry.make(record: record, arrivalSequence: nextArrivalSequence)
    }

    private func makeEntries(from records: [LogRecord]) -> [LogEntry] {
        records.map { makeEntry(from: $0) }
    }

    /// Merges incoming entries with existing entries, deduplicating only records with a server-assigned
    /// ``LogRecord/recordID`` while preserving all distinct ID-less live entries, maintaining newest-first
    /// order, and evicting the oldest entries beyond `maxCount`.
    internal static func mergeAndBound(
        existing: [LogEntry],
        incoming: [LogEntry],
        maxCount: Int
    ) -> [LogEntry] {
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

        if sorted.count > maxCount {
            sorted.removeLast(sorted.count - maxCount)
        }
        return sorted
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
