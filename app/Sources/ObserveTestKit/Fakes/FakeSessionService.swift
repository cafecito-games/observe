// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``SessionService`` supporting fixture rollups and feedback,
/// empty responses, arbitrary ``ObserveError`` failures, controllable delays, and query recording.
public final class FakeSessionService: SessionService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let sessionsStub: FakeEndpointStub<SessionQuery, [SessionRollup]>
    private let feedbackStub: FakeEndpointStub<FeedbackQuery, [FeedbackRecord]>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        sessionsResponse: FakeResponse<[SessionRollup]> = .success([]),
        feedbackResponse: FakeResponse<[FeedbackRecord]> = .success([]),
        delay: FakeDelay = .none
    ) {
        self.sessionsStub = FakeEndpointStub(defaultResponse: sessionsResponse)
        self.feedbackStub = FakeEndpointStub(defaultResponse: feedbackResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated session and feedback fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeSessionService {
        FakeSessionService(
            sessionsResponse: .success(try ObserveContractFixtures.populatedSessions()),
            feedbackResponse: .success(try ObserveContractFixtures.populatedFeedback()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with real server-captured empty session and feedback fixtures.
    public static func empty(delay: FakeDelay = .none) throws -> FakeSessionService {
        FakeSessionService(
            sessionsResponse: .success(try ObserveContractFixtures.emptySessions()),
            feedbackResponse: .success(try ObserveContractFixtures.emptyFeedback()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all session endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeSessionService {
        FakeSessionService(
            sessionsResponse: .failure(error),
            feedbackResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchSessionsCallCount: Int { sessionsStub.callCount }
    public var recordedSessionQueries: [SessionQuery] { sessionsStub.recordedInputs }
    public var fetchFeedbackCallCount: Int { feedbackStub.callCount }
    public var recordedFeedbackQueries: [FeedbackQuery] { feedbackStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

    public func setSessionsResponse(_ response: FakeResponse<[SessionRollup]>) {
        sessionsStub.setDefaultResponse(response)
    }

    public func enqueueSessionsResponse(_ response: FakeResponse<[SessionRollup]>) {
        sessionsStub.enqueueResponse(response)
    }

    public func setSessionsHandler(_ handler: (@Sendable (SessionQuery) async throws -> [SessionRollup])?) {
        sessionsStub.setHandler(handler)
    }

    public func setFeedbackResponse(_ response: FakeResponse<[FeedbackRecord]>) {
        feedbackStub.setDefaultResponse(response)
    }

    public func enqueueFeedbackResponse(_ response: FakeResponse<[FeedbackRecord]>) {
        feedbackStub.enqueueResponse(response)
    }

    public func setFeedbackHandler(_ handler: (@Sendable (FeedbackQuery) async throws -> [FeedbackRecord])?) {
        feedbackStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        sessionsStub.resetRecordedCalls()
        feedbackStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchSessions(_ query: SessionQuery) async throws -> [SessionRollup] {
        let delay = serviceState.withLock { $0.delay }
        return try await sessionsStub.execute(query, fallbackDelay: delay)
    }

    public func fetchFeedback(_ query: FeedbackQuery) async throws -> [FeedbackRecord] {
        let delay = serviceState.withLock { $0.delay }
        return try await feedbackStub.execute(query, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
