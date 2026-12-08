// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``LogService`` supporting fixture pages, empty pages,
/// arbitrary ``ObserveError`` failures, controllable delays, and query recording.
public final class FakeLogService: LogService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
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

    public func resetRecordedCalls() {
        logsStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchLogs(_ query: LogQuery) async throws -> LogPage {
        let delay = serviceState.withLock { $0.delay }
        return try await logsStub.execute(query, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
