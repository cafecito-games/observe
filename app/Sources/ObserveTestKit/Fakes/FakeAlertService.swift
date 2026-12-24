// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``AlertService`` supporting fixture payloads, empty snapshots,
/// arbitrary ``ObserveError`` failures, controllable delays, and call recording.
public final class FakeAlertService: AlertService, Sendable {
    private let alertsStub: FakeEndpointStub<Int?, AlertsSnapshot>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    /// Creates a fake alert service defaulting to an empty ``AlertsSnapshot``.
    public init(
        response: FakeResponse<AlertsSnapshot> = .success(AlertsSnapshot(states: [], history: [])),
        delay: FakeDelay = .none
    ) {
        self.alertsStub = FakeEndpointStub(defaultResponse: response)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with the real server-captured populated alerts fixture.
    public static func populated(delay: FakeDelay = .none) throws -> FakeAlertService {
        FakeAlertService(
            response: .success(try ObserveContractFixtures.populatedAlerts()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with the real server-captured empty alerts fixture.
    public static func empty(delay: FakeDelay = .none) throws -> FakeAlertService {
        FakeAlertService(
            response: .success(try ObserveContractFixtures.emptyAlerts()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` on every call.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeAlertService {
        FakeAlertService(response: .failure(error), delay: delay)
    }

    public var fetchAlertsCallCount: Int {
        alertsStub.callCount
    }

    public var recordedHistoryLimits: [Int?] {
        alertsStub.recordedInputs
    }

    public var invalidateCacheCallCount: Int {
        serviceState.withLock { $0.invalidateCacheCallCount }
    }

    public func setResponse(_ response: FakeResponse<AlertsSnapshot>) {
        alertsStub.setDefaultResponse(response)
    }

    public func enqueueResponse(_ response: FakeResponse<AlertsSnapshot>) {
        alertsStub.enqueueResponse(response)
    }

    public func setHandler(_ handler: (@Sendable (Int?) async throws -> AlertsSnapshot)?) {
        alertsStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        alertsStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchAlerts(historyLimit: Int?) async throws -> AlertsSnapshot {
        let delay = serviceState.withLock { $0.delay }
        return try await alertsStub.execute(historyLimit, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
