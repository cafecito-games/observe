// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Deterministic `Sendable` controller for driving a single fake SSE log tail stream in tests.
///
/// Events yielded or terminal errors injected before the consumer attaches are buffered and
/// delivered immediately when the stream opens, eliminating startup races in tests.
public final class FakeLogTailChannel: Sendable {
    private enum PendingItem: Sendable {
        case record(LogRecord)
        case finish
        case fail(any Error)
    }

    private struct State: Sendable {
        var continuation: AsyncThrowingStream<LogRecord, any Error>.Continuation?
        var pendingItems: [PendingItem] = []
        var isConnected = false
        var isTerminated = false
        var connectWaiters: [CheckedContinuation<Void, Never>] = []
        var terminationWaiters: [CheckedContinuation<Void, Never>] = []
    }

    private let state = OSAllocatedUnfairLock(initialState: State())

    public init() {}

    /// `true` once ``FakeLogService/tailLogs(_:)`` has bound this channel to an active stream.
    public var isConnected: Bool {
        state.withLock { $0.isConnected }
    }

    /// `true` once the stream has finished, failed, or been cancelled by the consumer.
    public var isTerminated: Bool {
        state.withLock { $0.isTerminated }
    }

    /// Suspends until a consumer connects to this channel via ``FakeLogService/tailLogs(_:)``.
    public func waitUntilConnected() async {
        await withCheckedContinuation { continuation in
            let alreadyConnected = state.withLock { current -> Bool in
                if current.isConnected {
                    return true
                }
                current.connectWaiters.append(continuation)
                return false
            }
            if alreadyConnected {
                continuation.resume()
            }
        }
    }

    /// Suspends until the stream terminates (finishes, fails, or is cancelled).
    public func waitUntilTerminated() async {
        await withCheckedContinuation { continuation in
            let alreadyTerminated = state.withLock { current -> Bool in
                if current.isTerminated {
                    return true
                }
                current.terminationWaiters.append(continuation)
                return false
            }
            if alreadyTerminated {
                continuation.resume()
            }
        }
    }

    /// Emits a single ``LogRecord`` into the active stream (or buffers it until connected).
    public func yield(_ record: LogRecord) {
        enqueueOrSend(.record(record))
    }

    /// Emits a sequence of ``LogRecord`` values in order.
    public func yield(contentsOf records: [LogRecord]) {
        for record in records {
            enqueueOrSend(.record(record))
        }
    }

    /// Closes the stream cleanly (simulating a server EOF / graceful disconnect).
    public func finish() {
        enqueueOrSend(.finish)
    }

    /// Terminates the stream with an error (simulating a transient drop or terminal auth/pin failure).
    public func fail(_ error: any Error) {
        enqueueOrSend(.fail(error))
    }

    private func enqueueOrSend(_ item: PendingItem) {
        let continuation = state.withLock { current -> AsyncThrowingStream<LogRecord, any Error>.Continuation? in
            guard !current.isTerminated else {
                return nil
            }
            if let continuation = current.continuation {
                return continuation
            }
            current.pendingItems.append(item)
            return nil
        }
        guard let continuation else {
            return
        }
        switch item {
        case .record(let record):
            continuation.yield(record)
        case .finish:
            continuation.finish()
        case .fail(let error):
            continuation.finish(throwing: error)
        }
    }

    private struct ConnectSnapshot: Sendable {
        let pendingItems: [PendingItem]
        let connectWaiters: [CheckedContinuation<Void, Never>]
    }

    internal func makeStream(
        onTerminate: @escaping @Sendable (Bool) -> Void
    ) -> AsyncThrowingStream<LogRecord, any Error> {
        AsyncThrowingStream { continuation in
            let snapshot = state.withLock { current -> ConnectSnapshot in
                current.continuation = continuation
                current.isConnected = true
                let items = current.pendingItems
                current.pendingItems.removeAll()
                let waiters = current.connectWaiters
                current.connectWaiters.removeAll()
                return ConnectSnapshot(pendingItems: items, connectWaiters: waiters)
            }

            for waiter in snapshot.connectWaiters {
                waiter.resume()
            }

            continuation.onTermination = { [weak self] termination in
                let wasCancelled: Bool
                if case .cancelled = termination {
                    wasCancelled = true
                } else {
                    wasCancelled = false
                }
                let waiters =
                    self?.state.withLock { current -> [CheckedContinuation<Void, Never>] in
                        current.continuation = nil
                        current.isTerminated = true
                        let pending = current.terminationWaiters
                        current.terminationWaiters.removeAll()
                        return pending
                    } ?? []
                for waiter in waiters {
                    waiter.resume()
                }
                onTerminate(wasCancelled)
            }

            for item in snapshot.pendingItems {
                switch item {
                case .record(let record):
                    continuation.yield(record)
                case .finish:
                    continuation.finish()
                    return
                case .fail(let error):
                    continuation.finish(throwing: error)
                    return
                }
            }
        }
    }
}

/// Hand-written `Sendable` fake for ``LogService`` supporting fixture pages, empty pages,
/// arbitrary ``ObserveError`` failures, controllable delays, query recording, and controllable
/// live SSE tail streams.
public final class FakeLogService: LogService, Sendable {
    public typealias TailHandler = @Sendable (LogQuery) -> AsyncThrowingStream<LogRecord, any Error>

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
        var recordedTailQueries: [LogQuery] = []
        var queuedTailChannels: [FakeLogTailChannel] = []
        var tailHandler: TailHandler?
        var activeTailConnectionCount: Int = 0
        var cancelledTailCount: Int = 0
        var tailCallWaiters: [(targetCount: Int, continuation: CheckedContinuation<Void, Never>)] = []
    }

    private let logsStub: FakeEndpointStub<LogQuery, LogPage>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        response: FakeResponse<LogPage> = .success(LogPage(logs: [], nextCursor: nil, hasMore: false)),
        delay: FakeDelay = .none
    ) {
        self.logsStub = FakeEndpointStub(defaultResponse: response)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with the real server-captured populated logs fixture.
    public static func populated(delay: FakeDelay = .none) throws -> FakeLogService {
        FakeLogService(
            response: .success(try ObserveContractFixtures.populatedLogs()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with the real server-captured empty logs fixture.
    public static func empty(delay: FakeDelay = .none) throws -> FakeLogService {
        FakeLogService(
            response: .success(try ObserveContractFixtures.emptyLogs()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` on every log query.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeLogService {
        FakeLogService(response: .failure(error), delay: delay)
    }

    public var fetchLogsCallCount: Int { logsStub.callCount }
    public var recordedLogQueries: [LogQuery] { logsStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }
    public var tailLogsCallCount: Int { serviceState.withLock { $0.recordedTailQueries.count } }
    public var recordedTailQueries: [LogQuery] { serviceState.withLock { $0.recordedTailQueries } }
    public var activeTailConnectionCount: Int { serviceState.withLock { $0.activeTailConnectionCount } }
    public var cancelledTailCount: Int { serviceState.withLock { $0.cancelledTailCount } }

    public func setResponse(_ response: FakeResponse<LogPage>) {
        logsStub.setDefaultResponse(response)
    }

    public func enqueueResponse(_ response: FakeResponse<LogPage>) {
        logsStub.enqueueResponse(response)
    }

    public func setHandler(_ handler: (@Sendable (LogQuery) async throws -> LogPage)?) {
        logsStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    /// Installs a custom handler for ``tailLogs(_:)`` calls (overrides queued channels when set).
    public func setTailHandler(_ handler: TailHandler?) {
        serviceState.withLock { $0.tailHandler = handler }
    }

    /// Enqueues a controllable ``FakeLogTailChannel`` returned by the next ``tailLogs(_:)`` call.
    @discardableResult
    public func enqueueTailChannel() -> FakeLogTailChannel {
        let channel = FakeLogTailChannel()
        serviceState.withLock { $0.queuedTailChannels.append(channel) }
        return channel
    }

    /// Enqueues a tail stream that immediately fails with `error` once subscribed.
    public func enqueueTailError(_ error: ObserveError) {
        let channel = enqueueTailChannel()
        channel.fail(error)
    }

    /// Enqueues a tail stream preloaded with `records`, optionally closing cleanly afterwards.
    @discardableResult
    public func enqueueTailRecords(
        _ records: [LogRecord],
        finishAfter: Bool = false
    ) -> FakeLogTailChannel {
        let channel = enqueueTailChannel()
        channel.yield(contentsOf: records)
        if finishAfter {
            channel.finish()
        }
        return channel
    }

    /// Suspends until ``tailLogsCallCount`` reaches at least `count`.
    public func waitForTailCalls(count: Int) async {
        await withCheckedContinuation { continuation in
            let alreadySatisfied = serviceState.withLock { state -> Bool in
                if state.recordedTailQueries.count >= count {
                    return true
                }
                state.tailCallWaiters.append((count, continuation))
                return false
            }
            if alreadySatisfied {
                continuation.resume()
            }
        }
    }

    public func resetRecordedCalls() {
        logsStub.resetRecordedCalls()
        serviceState.withLock { state in
            state.invalidateCacheCallCount = 0
            state.recordedTailQueries.removeAll()
            state.cancelledTailCount = 0
        }
    }

    public func fetchLogs(_ query: LogQuery) async throws -> LogPage {
        let delay = serviceState.withLock { $0.delay }
        return try await logsStub.execute(query, fallbackDelay: delay)
    }

    private struct TailDispatch: Sendable {
        let customHandler: TailHandler?
        let queuedChannel: FakeLogTailChannel?
        let satisfiedWaiters: [CheckedContinuation<Void, Never>]
    }

    public func tailLogs(_ query: LogQuery) -> AsyncThrowingStream<LogRecord, any Error> {
        let dispatch = recordTailCallAndDequeue(for: query)
        for waiter in dispatch.satisfiedWaiters {
            waiter.resume()
        }

        let onTerminate: @Sendable (Bool) -> Void = { [weak self] wasCancelled in
            self?.serviceState.withLock { state in
                state.activeTailConnectionCount = max(0, state.activeTailConnectionCount - 1)
                if wasCancelled {
                    state.cancelledTailCount += 1
                }
            }
        }

        if let customHandler = dispatch.customHandler {
            return forwardCustomTailStream(customHandler(query), onTerminate: onTerminate)
        }

        let channel = dispatch.queuedChannel ?? FakeLogTailChannel()
        return channel.makeStream(onTerminate: onTerminate)
    }

    private func recordTailCallAndDequeue(for query: LogQuery) -> TailDispatch {
        serviceState.withLock { state in
            state.recordedTailQueries.append(query)
            state.activeTailConnectionCount += 1

            let currentCount = state.recordedTailQueries.count
            var readyWaiters: [CheckedContinuation<Void, Never>] = []
            state.tailCallWaiters.removeAll { waiter in
                if currentCount >= waiter.targetCount {
                    readyWaiters.append(waiter.continuation)
                    return true
                }
                return false
            }

            if let handler = state.tailHandler {
                return TailDispatch(customHandler: handler, queuedChannel: nil, satisfiedWaiters: readyWaiters)
            }
            let channel = state.queuedTailChannels.isEmpty ? nil : state.queuedTailChannels.removeFirst()
            return TailDispatch(customHandler: nil, queuedChannel: channel, satisfiedWaiters: readyWaiters)
        }
    }

    private func forwardCustomTailStream(
        _ upstream: AsyncThrowingStream<LogRecord, any Error>,
        onTerminate: @escaping @Sendable (Bool) -> Void
    ) -> AsyncThrowingStream<LogRecord, any Error> {
        AsyncThrowingStream { continuation in
            let forwardTask = Task {
                do {
                    for try await record in upstream {
                        continuation.yield(record)
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { termination in
                forwardTask.cancel()
                if case .cancelled = termination {
                    onTerminate(true)
                } else {
                    onTerminate(false)
                }
            }
        }
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
