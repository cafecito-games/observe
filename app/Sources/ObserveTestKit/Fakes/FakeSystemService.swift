// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``SystemService`` covering health, readiness, server stats,
/// and project list endpoints with fixtures, empty states, errors, delays, and call counts.
public final class FakeSystemService: SystemService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let healthStub: FakeEndpointStub<Int, HealthStatus>
    private let readinessStub: FakeEndpointStub<Int, ReadinessStatus>
    private let statsStub: FakeEndpointStub<Int, ServerStats>
    private let projectsStub: FakeEndpointStub<Int, [ProjectSummary]>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        healthResponse: FakeResponse<HealthStatus> = .success(.ok),
        readinessResponse: FakeResponse<ReadinessStatus> = .success(.ready),
        statsResponse: FakeResponse<ServerStats> = .success(
            ServerStats(
                uptimeSeconds: 0,
                envelopesAccepted: 0,
                envelopesRejected: 0,
                metricsIngested: 0,
                logsIngested: 0,
                eventsIngested: 0,
                attachmentsStored: 0,
                feedbackIngested: 0,
                transactionsStored: 0,
                sessionsIngested: 0,
                sdkDiscardedEvents: 0,
                unknownItems: 0,
                droppedOnBackpressure: 0,
                queueDepth: 0,
                seriesCount: 0,
                totalDiskBytes: 0,
                partitions: []
            )
        ),
        projectsResponse: FakeResponse<[ProjectSummary]> = .success([]),
        delay: FakeDelay = .none
    ) {
        self.healthStub = FakeEndpointStub(defaultResponse: healthResponse)
        self.readinessStub = FakeEndpointStub(defaultResponse: readinessResponse)
        self.statsStub = FakeEndpointStub(defaultResponse: statsResponse)
        self.projectsStub = FakeEndpointStub(defaultResponse: projectsResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated system fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeSystemService {
        FakeSystemService(
            healthResponse: .success(try ObserveContractFixtures.populatedHealth()),
            readinessResponse: .success(try ObserveContractFixtures.populatedReadiness()),
            statsResponse: .success(try ObserveContractFixtures.populatedServerStats()),
            projectsResponse: .success(try ObserveContractFixtures.populatedProjects()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with real server-captured empty system fixtures.
    public static func empty(delay: FakeDelay = .none) throws -> FakeSystemService {
        FakeSystemService(
            healthResponse: .success(try ObserveContractFixtures.emptyHealth()),
            readinessResponse: .success(try ObserveContractFixtures.emptyReadiness()),
            statsResponse: .success(try ObserveContractFixtures.emptyServerStats()),
            projectsResponse: .success(try ObserveContractFixtures.emptyProjects()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all system endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeSystemService {
        FakeSystemService(
            healthResponse: .failure(error),
            readinessResponse: .failure(error),
            statsResponse: .failure(error),
            projectsResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchHealthCallCount: Int { healthStub.callCount }
    public var fetchReadinessCallCount: Int { readinessStub.callCount }
    public var fetchServerStatsCallCount: Int { statsStub.callCount }
    public var fetchProjectsCallCount: Int { projectsStub.callCount }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

    public func setHealthResponse(_ response: FakeResponse<HealthStatus>) {
        healthStub.setDefaultResponse(response)
    }

    public func enqueueHealthResponse(_ response: FakeResponse<HealthStatus>) {
        healthStub.enqueueResponse(response)
    }

    public func setReadinessResponse(_ response: FakeResponse<ReadinessStatus>) {
        readinessStub.setDefaultResponse(response)
    }

    public func enqueueReadinessResponse(_ response: FakeResponse<ReadinessStatus>) {
        readinessStub.enqueueResponse(response)
    }

    public func setServerStatsResponse(_ response: FakeResponse<ServerStats>) {
        statsStub.setDefaultResponse(response)
    }

    public func enqueueServerStatsResponse(_ response: FakeResponse<ServerStats>) {
        statsStub.enqueueResponse(response)
    }

    public func setProjectsResponse(_ response: FakeResponse<[ProjectSummary]>) {
        projectsStub.setDefaultResponse(response)
    }

    public func enqueueProjectsResponse(_ response: FakeResponse<[ProjectSummary]>) {
        projectsStub.enqueueResponse(response)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        healthStub.resetRecordedCalls()
        readinessStub.resetRecordedCalls()
        statsStub.resetRecordedCalls()
        projectsStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchHealth() async throws -> HealthStatus {
        let delay = serviceState.withLock { $0.delay }
        return try await healthStub.execute(0, fallbackDelay: delay)
    }

    public func fetchReadiness() async throws -> ReadinessStatus {
        let delay = serviceState.withLock { $0.delay }
        return try await readinessStub.execute(0, fallbackDelay: delay)
    }

    public func fetchServerStats() async throws -> ServerStats {
        let delay = serviceState.withLock { $0.delay }
        return try await statsStub.execute(0, fallbackDelay: delay)
    }

    public func fetchProjects() async throws -> [ProjectSummary] {
        let delay = serviceState.withLock { $0.delay }
        return try await projectsStub.execute(0, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
