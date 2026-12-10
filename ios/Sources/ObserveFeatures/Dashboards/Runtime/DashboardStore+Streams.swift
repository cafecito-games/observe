// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal struct StreamRuntimeState {
        var token: UInt64
        var buffer: DashboardLogStreamBuffer
        var streamState: LogTailStreamState
        var lastUpdatedAt: Date?
        var refreshError: ObserveError?
        var isTaskRunning: Bool
    }

    private enum StreamAttemptOutcome {
        case cancelled
        case transientDisconnect(ObserveError?)
        case terminalFailure(ObserveError)
    }

    // MARK: - Reconciliation & Lifecycle

    /// Immediately cancels and removes any active SSE stream no longer allowed by `nextPlan`,
    /// ensuring collapsed sections, variable changes, or revision swaps never leave obsolete
    /// streams connected while asynchronous metric discovery is still in flight.
    internal func cancelObsoleteStreamsImmediately(against nextPlan: DashboardQueryPlan) {
        let partition = partitionStreamRequests(in: nextPlan)
        let allowedSet = Set(partition.allowed)

        for existingRequest in Array(activeStreamStates.keys) where !allowedSet.contains(existingRequest) {
            activeStreamStates.removeValue(forKey: existingRequest)
            taskBag.cancelStream(for: existingRequest)
        }
    }

    internal func reconcileStreams(
        for compiledPlan: DashboardQueryPlan,
        reconnectFailedOrStopped: Bool
    ) {
        guard isExecutionActive else {
            stopAllStreams()
            return
        }

        let partition = partitionStreamRequests(in: compiledPlan)
        let allowedSet = Set(partition.allowed)

        // Cancel and remove any stream no longer in the allowed active set.
        for existingRequest in Array(activeStreamStates.keys) where !allowedSet.contains(existingRequest) {
            activeStreamStates.removeValue(forKey: existingRequest)
            taskBag.cancelStream(for: existingRequest)
        }

        // Start streams for newly planned (or previously stopped/failed when requested) keys, capped at 2.
        for streamRequest in partition.allowed {
            if let existing = activeStreamStates[streamRequest] {
                if existing.isTaskRunning {
                    publishStreamSnapshot(for: streamRequest, state: existing, in: compiledPlan)
                    continue
                }
                let shouldRestart: Bool
                switch existing.streamState {
                case .idle, .stopped:
                    shouldRestart = true
                case .failed(let error):
                    shouldRestart = reconnectFailedOrStopped && !error.requiresReenrollment
                case .connecting, .connected, .reconnecting:
                    shouldRestart = true
                }
                if shouldRestart {
                    startStreamTask(for: streamRequest, preserving: existing, in: compiledPlan)
                } else {
                    publishStreamSnapshot(for: streamRequest, state: existing, in: compiledPlan)
                }
            } else {
                startStreamTask(for: streamRequest, preserving: nil, in: compiledPlan)
            }
        }
    }

    internal func reconnectStream(
        for streamRequest: CanonicalLogStreamRequest,
        in currentPlan: DashboardQueryPlan
    ) {
        guard isExecutionActive, !excessStreamKeys.contains(streamRequest) else {
            return
        }
        let existing = activeStreamStates[streamRequest]
        startStreamTask(for: streamRequest, preserving: existing, in: currentPlan)
    }

    internal func stopAllStreams() {
        streamGeneration &+= 1
        taskBag.cancelAllStreams()

        for (streamRequest, var state) in activeStreamStates {
            state.isTaskRunning = false
            if case .failed = state.streamState {
                // Preserve terminal failure state (for example, reenrollment auth failure).
            } else {
                state.streamState = .stopped
            }
            activeStreamStates[streamRequest] = state
            if let currentPlan = plan {
                publishStreamSnapshot(for: streamRequest, state: state, in: currentPlan)
            }
        }
    }

    private func startStreamTask(
        for streamRequest: CanonicalLogStreamRequest,
        preserving existing: StreamRuntimeState?,
        in currentPlan: DashboardQueryPlan
    ) {
        streamGeneration &+= 1
        let token = streamGeneration

        let buffer = existing?.buffer ?? DashboardLogStreamBuffer(maxCount: streamRequest.effectiveBufferLimit)
        let state = StreamRuntimeState(
            token: token,
            buffer: buffer,
            streamState: .connecting,
            lastUpdatedAt: existing?.lastUpdatedAt,
            refreshError: nil,
            isTaskRunning: true
        )
        activeStreamStates[streamRequest] = state
        publishStreamSnapshot(for: streamRequest, state: state, in: currentPlan)

        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            await self.runLogStreamReconnectLoop(for: streamRequest, token: token)
        }
        taskBag.setStreamTask(task, for: streamRequest)
    }

    // MARK: - Reconnect Loop & Stream Consumption

    private func runLogStreamReconnectLoop(
        for streamRequest: CanonicalLogStreamRequest,
        token: UInt64
    ) async {
        defer {
            if var state = activeStreamStates[streamRequest], state.token == token {
                state.isTaskRunning = false
                activeStreamStates[streamRequest] = state
            }
        }

        var reconnectAttempt = 0

        while !Task.isCancelled && isStreamTokenActive(token, for: streamRequest) {
            let outcome = await consumeSingleStreamAttempt(
                for: streamRequest,
                token: token,
                reconnectAttempt: &reconnectAttempt
            )

            guard isStreamTokenActive(token, for: streamRequest) else {
                return
            }

            switch outcome {
            case .cancelled:
                return

            case .terminalFailure(let error):
                applyTerminalStreamFailure(error, for: streamRequest, token: token)
                return

            case .transientDisconnect(let error):
                reconnectAttempt += 1
                guard let delaySeconds = nextStreamReconnectDelay(attempt: reconnectAttempt, failure: error) else {
                    let exhaustedError = error ?? .unreachable(message: "Log stream disconnected.")
                    applyTerminalStreamFailure(exhaustedError, for: streamRequest, token: token)
                    return
                }
                updateStreamState(for: streamRequest, token: token) { state in
                    state.streamState = .reconnecting(
                        attempt: reconnectAttempt,
                        nextRetryDelay: delaySeconds
                    )
                    state.refreshError = error
                }
                do {
                    try await streamReconnectSleep(.seconds(delaySeconds))
                } catch {
                    return
                }
            }
        }
    }

    private func consumeSingleStreamAttempt(
        for streamRequest: CanonicalLogStreamRequest,
        token: UInt64,
        reconnectAttempt: inout Int
    ) async -> StreamAttemptOutcome {
        if reconnectAttempt == 0 {
            updateStreamState(for: streamRequest, token: token) { state in
                state.streamState = .connected
                state.refreshError = nil
            }
        }

        let stream = services.logs.tailLogs(streamRequest.logQuery)
        do {
            for try await record in stream {
                guard isStreamTokenActive(token, for: streamRequest), !Task.isCancelled else {
                    return .cancelled
                }
                if reconnectAttempt > 0 || activeStreamStates[streamRequest]?.streamState != .connected {
                    reconnectAttempt = 0
                }
                ingestLiveLogRecord(record, for: streamRequest, token: token)
            }
        } catch {
            guard isStreamTokenActive(token, for: streamRequest), !Task.isCancelled else {
                return .cancelled
            }
            let classified = Self.classifyError(error)
            if classified == .cancelled {
                return .cancelled
            }
            return classified.isRetryable
                ? .transientDisconnect(classified)
                : .terminalFailure(classified)
        }

        guard isStreamTokenActive(token, for: streamRequest), !Task.isCancelled else {
            return .cancelled
        }
        return .transientDisconnect(nil)
    }

    private func ingestLiveLogRecord(
        _ record: LogRecord,
        for streamRequest: CanonicalLogStreamRequest,
        token: UInt64
    ) {
        updateStreamState(for: streamRequest, token: token) { state in
            state.buffer.ingest(record)
            state.streamState = .connected
            state.refreshError = nil
            state.lastUpdatedAt = clock()
        }
    }

    private func applyTerminalStreamFailure(
        _ error: ObserveError,
        for streamRequest: CanonicalLogStreamRequest,
        token: UInt64
    ) {
        if error.requiresReenrollment {
            updateStreamState(for: streamRequest, token: token) { state in
                state.streamState = .failed(error)
                state.refreshError = error
                state.isTaskRunning = false
            }
            handleReenrollmentRequired(error)
            return
        }

        updateStreamState(for: streamRequest, token: token) { state in
            state.streamState = .failed(error)
            state.refreshError = error
            state.isTaskRunning = false
        }
    }

    private func updateStreamState(
        for streamRequest: CanonicalLogStreamRequest,
        token: UInt64,
        mutate: (inout StreamRuntimeState) -> Void
    ) {
        guard var state = activeStreamStates[streamRequest], state.token == token else {
            return
        }
        mutate(&state)
        activeStreamStates[streamRequest] = state
        if let currentPlan = plan {
            publishStreamSnapshot(for: streamRequest, state: state, in: currentPlan)
        }
    }

    private func publishStreamSnapshot(
        for streamRequest: CanonicalLogStreamRequest,
        state: StreamRuntimeState,
        in currentPlan: DashboardQueryPlan
    ) {
        let requestKey = DashboardRequestKey.logStream(streamRequest)
        let snapshot = DashboardLogStreamSnapshot(
            entries: state.buffer.entries,
            bufferLimit: state.buffer.maxCount,
            didEvictRecords: state.buffer.didEvictRecords,
            streamState: state.streamState,
            lastUpdatedAt: state.lastUpdatedAt
        )

        let loadState: Loadable<DashboardRequestPayload>
        let refreshError: ObserveError?
        switch state.streamState {
        case .failed(let error) where !state.buffer.hasReceivedRecord:
            loadState = .failed(error)
            refreshError = nil
        case .failed(let error):
            loadState = .loaded(.logStream(snapshot))
            refreshError = error
        case .connecting where !state.buffer.hasReceivedRecord:
            loadState = .loading
            refreshError = nil
        case .idle, .connecting, .connected, .reconnecting, .stopped:
            loadState = .loaded(.logStream(snapshot))
            refreshError = state.refreshError
        }

        requestStates[requestKey] = DashboardRequestEntryState(
            loadState: loadState,
            isRefreshing: state.streamState == .connecting,
            refreshError: refreshError,
            lastSucceededAt: state.lastUpdatedAt
        )
        projectDependents(of: requestKey, in: currentPlan)
    }

    private func nextStreamReconnectDelay(
        attempt: Int,
        failure: ObserveError?
    ) -> TimeInterval? {
        if let maxAttempts = streamReconnectPolicy.maxAttempts, attempt > maxAttempts {
            return nil
        }
        let retryAfter: TimeInterval?
        if case .rateLimited(let headerDelay, _) = failure {
            retryAfter = headerDelay
        } else {
            retryAfter = nil
        }
        return streamReconnectPolicy.delay(
            forAttempt: attempt,
            retryAfter: retryAfter,
            randomUnit: randomUnit
        )
    }

    private func isStreamTokenActive(
        _ token: UInt64,
        for streamRequest: CanonicalLogStreamRequest
    ) -> Bool {
        guard isExecutionActive,
            let state = activeStreamStates[streamRequest],
            state.token == token
        else {
            return false
        }
        return true
    }
}
