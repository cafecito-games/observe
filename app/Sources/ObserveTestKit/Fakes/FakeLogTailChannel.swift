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
