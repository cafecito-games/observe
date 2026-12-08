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

            let merged = Self.mergeAndBound(existing: [], incoming: page.logs, maxCount: maxBufferCount)
            records = merged
            nextCursor = page.nextCursor
            hasMoreHistory = page.hasMore && page.nextCursor != nil && merged.count < maxBufferCount
            lastUpdatedAt = now()
            loadState = .loaded(records)

            if shouldStartTail {
                startTailLoop(query: tailQuery, generation: generation)
            } else {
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

            let merged = Self.mergeAndBound(existing: records, incoming: page.logs, maxCount: maxBufferCount)
            records = merged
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
        if reconnectAttempt == 0 {
            streamState = .connected
        }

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
        if isPaused {
            pendingBufferedRecords = Self.mergeAndBound(
                existing: pendingBufferedRecords,
                incoming: [record],
                maxCount: maxBufferCount
            )
            return
        }

        records = Self.mergeAndBound(
            existing: records,
            incoming: [record],
            maxCount: maxBufferCount
        )
        pruneExpandedIDs()
        loadState = .loaded(records)
    }

    internal func flushPendingBufferedRecords() {
        guard !pendingBufferedRecords.isEmpty else {
            return
        }
        let pending = pendingBufferedRecords
        pendingBufferedRecords.removeAll()
        records = Self.mergeAndBound(
            existing: records,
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
        let activeIDs = Set(records.map(\.id))
        expandedRecordIDs.formIntersection(activeIDs)
    }

    /// Merges incoming records with existing records, deduplicating by record identity,
    /// preserving newest-first order, and evicting the oldest entries beyond `maxCount`.
    internal static func mergeAndBound(
        existing: [LogRecord],
        incoming: [LogRecord],
        maxCount: Int
    ) -> [LogRecord] {
        var byID: [String: LogRecord] = [:]
        byID.reserveCapacity(existing.count + incoming.count)

        for record in existing {
            byID[record.id] = record
        }
        for record in incoming {
            byID[record.id] = record
        }

        var sorted = Array(byID.values)
        sorted.sort { lhs, rhs in
            if lhs.timestamp != rhs.timestamp {
                return lhs.timestamp > rhs.timestamp
            }
            switch (lhs.recordID, rhs.recordID) {
            case (let leftID?, let rightID?) where leftID != rightID:
                return leftID > rightID
            default:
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
