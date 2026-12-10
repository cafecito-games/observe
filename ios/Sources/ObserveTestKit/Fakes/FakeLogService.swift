// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``LogService`` supporting fixture pages, empty pages,
/// arbitrary ``ObserveError`` failures, controllable delays, query recording, and controllable
/// live SSE tail streams.
public final class FakeLogService: LogService, Sendable {
    public typealias TailHandler = @Sendable (LogQuery) -> AsyncThrowingStream<LogRecord, any Error>

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var facetsDelay: FakeDelay?
        var invalidateCacheCallCount: Int = 0
        var recordedTailQueries: [LogQuery] = []
        var queuedTailChannels: [FakeLogTailChannel] = []
        var tailHandler: TailHandler?
        var activeTailConnectionCount: Int = 0
        var cancelledTailCount: Int = 0
        var tailCallWaiters: [(targetCount: Int, continuation: CheckedContinuation<Void, Never>)] = []
    }

    private let logsStub: FakeEndpointStub<LogQuery, LogPage>
    private let facetsStub: FakeEndpointStub<LogFacetQuery, LogFacetsResult>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        response: FakeResponse<LogPage> = .success(LogPage(logs: [], nextCursor: nil, hasMore: false)),
        facetsResponse: FakeResponse<LogFacetsResult> = .success(
            LogFacetsResult(
                from: Date(timeIntervalSince1970: 1_765_200_000),
                to: Date(timeIntervalSince1970: 1_765_203_600),
                matchingLogs: 0,
                fields: [],
                fieldsTruncated: false
            )
        ),
        delay: FakeDelay = .none
    ) {
        self.logsStub = FakeEndpointStub(defaultResponse: response)
        self.facetsStub = FakeEndpointStub(defaultResponse: facetsResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with the real server-captured populated logs and facets fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeLogService {
        FakeLogService(
            response: .success(try ObserveContractFixtures.populatedLogs()),
            facetsResponse: .success(try ObserveContractFixtures.populatedLogFacets()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with the real server-captured empty logs and facets fixtures.
    public static func empty(delay: FakeDelay = .none) throws -> FakeLogService {
        FakeLogService(
            response: .success(try ObserveContractFixtures.emptyLogs()),
            facetsResponse: .success(try ObserveContractFixtures.emptyLogFacets()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` on every log and facet query.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeLogService {
        FakeLogService(
            response: .failure(error),
            facetsResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchLogsCallCount: Int { logsStub.callCount }
    public var recordedLogQueries: [LogQuery] { logsStub.recordedInputs }
    public var fetchLogFacetsCallCount: Int { facetsStub.callCount }
    public var recordedFacetQueries: [LogFacetQuery] { facetsStub.recordedInputs }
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

    public func setFacetsResponse(_ response: FakeResponse<LogFacetsResult>) {
        facetsStub.setDefaultResponse(response)
    }

    public func enqueueFacetsResponse(_ response: FakeResponse<LogFacetsResult>) {
        facetsStub.enqueueResponse(response)
    }

    public func setFacetsHandler(_ handler: (@Sendable (LogFacetQuery) async throws -> LogFacetsResult)?) {
        facetsStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func setFacetsDelay(_ delay: FakeDelay?) {
        serviceState.withLock { $0.facetsDelay = delay }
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
        facetsStub.resetRecordedCalls()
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

    public func fetchLogFacets(_ query: LogFacetQuery) async throws -> LogFacetsResult {
        let delay = serviceState.withLock { $0.facetsDelay ?? $0.delay }
        return try await facetsStub.execute(query, fallbackDelay: delay)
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
