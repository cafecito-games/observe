// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``DashboardService`` supporting fixture payloads, empty
/// results, arbitrary ``ObserveError`` failures, controllable delays, and call recording.
public final class FakeDashboardService: DashboardService, Sendable {
    public struct RecordRequest: Sendable, Hashable {
        public let name: String
        public let expectedRevision: Int64?

        public init(name: String, expectedRevision: Int64?) {
            self.name = name
            self.expectedRevision = expectedRevision
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let listStub: FakeEndpointStub<Int, [DashboardSummary]>
    private let recordStub: FakeEndpointStub<RecordRequest, DashboardRecord>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        listResponse: FakeResponse<[DashboardSummary]> = .success([]),
        recordResponse: FakeResponse<DashboardRecord> = .failure(.notFound(message: "dashboard not found")),
        delay: FakeDelay = .none
    ) {
        self.listStub = FakeEndpointStub(defaultResponse: listResponse)
        self.recordStub = FakeEndpointStub(defaultResponse: recordResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with populated dashboard summary and complete version-1 record fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeDashboardService {
        FakeDashboardService(
            listResponse: .success(try ObserveContractFixtures.populatedDashboardSummaries()),
            recordResponse: .success(try ObserveContractFixtures.populatedDashboardRecord()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with an empty dashboard summary list and not-found record response.
    public static func empty(delay: FakeDelay = .none) throws -> FakeDashboardService {
        FakeDashboardService(
            listResponse: .success(try ObserveContractFixtures.emptyDashboardSummaries()),
            recordResponse: .failure(.notFound(message: "dashboard not found")),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all dashboard endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeDashboardService {
        FakeDashboardService(
            listResponse: .failure(error),
            recordResponse: .failure(error),
            delay: delay
        )
    }

    public var listDashboardsCallCount: Int { listStub.callCount }
    public var getDashboardCallCount: Int { recordStub.callCount }
    public var recordedRecordRequests: [RecordRequest] { recordStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

    public func setListResponse(_ response: FakeResponse<[DashboardSummary]>) {
        listStub.setDefaultResponse(response)
    }

    public func enqueueListResponse(_ response: FakeResponse<[DashboardSummary]>) {
        listStub.enqueueResponse(response)
    }

    public func setListHandler(_ handler: (@Sendable () async throws -> [DashboardSummary])?) {
        if let handler {
            listStub.setHandler { _ in try await handler() }
        } else {
            listStub.setHandler(nil)
        }
    }

    public func setRecordResponse(_ response: FakeResponse<DashboardRecord>) {
        recordStub.setDefaultResponse(response)
    }

    public func enqueueRecordResponse(_ response: FakeResponse<DashboardRecord>) {
        recordStub.enqueueResponse(response)
    }

    public func setRecordHandler(_ handler: (@Sendable (RecordRequest) async throws -> DashboardRecord)?) {
        recordStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        listStub.resetRecordedCalls()
        recordStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func listDashboards() async throws -> [DashboardSummary] {
        let delay = serviceState.withLock { $0.delay }
        return try await listStub.execute(0, fallbackDelay: delay)
    }

    public func getDashboard(name: String, expectedRevision: Int64?) async throws -> DashboardRecord {
        let delay = serviceState.withLock { $0.delay }
        let request = RecordRequest(name: name, expectedRevision: expectedRevision)
        return try await recordStub.execute(request, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
