// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``MetricService`` supporting fixture payloads, empty results,
/// arbitrary ``ObserveError`` failures, controllable delays, and query recording.
public final class FakeMetricService: MetricService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let namesStub: FakeEndpointStub<String?, [MetricNameInfo]>
    private let queryStub: FakeEndpointStub<MetricQuery, MetricQueryResult>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        metricNamesResponse: FakeResponse<[MetricNameInfo]> = .success([]),
        metricQueryResponse: FakeResponse<MetricQueryResult> = .success(
            MetricQueryResult(
                name: "",
                from: Date(timeIntervalSince1970: 0),
                to: Date(timeIntervalSince1970: 0),
                step: 60,
                series: []
            )
        ),
        delay: FakeDelay = .none
    ) {
        self.namesStub = FakeEndpointStub(defaultResponse: metricNamesResponse)
        self.queryStub = FakeEndpointStub(defaultResponse: metricQueryResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated metric names and query results.
    public static func populated(delay: FakeDelay = .none) throws -> FakeMetricService {
        FakeMetricService(
            metricNamesResponse: .success(try ObserveContractFixtures.populatedMetricNames()),
            metricQueryResponse: .success(try ObserveContractFixtures.populatedMetricQueryResult()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with real server-captured empty metric names and empty query results.
    public static func empty(delay: FakeDelay = .none) throws -> FakeMetricService {
        FakeMetricService(
            metricNamesResponse: .success(try ObserveContractFixtures.emptyMetricNames()),
            metricQueryResponse: .success(try ObserveContractFixtures.emptyMetricQueryResult()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all metric endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeMetricService {
        FakeMetricService(
            metricNamesResponse: .failure(error),
            metricQueryResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchMetricNamesCallCount: Int { namesStub.callCount }
    public var recordedMetricNameProjects: [String?] { namesStub.recordedInputs }
    public var fetchMetricsCallCount: Int { queryStub.callCount }
    public var recordedMetricQueries: [MetricQuery] { queryStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

    public func setMetricNamesResponse(_ response: FakeResponse<[MetricNameInfo]>) {
        namesStub.setDefaultResponse(response)
    }

    public func enqueueMetricNamesResponse(_ response: FakeResponse<[MetricNameInfo]>) {
        namesStub.enqueueResponse(response)
    }

    public func setMetricNamesHandler(_ handler: (@Sendable (String?) async throws -> [MetricNameInfo])?) {
        namesStub.setHandler(handler)
    }

    public func setMetricQueryResponse(_ response: FakeResponse<MetricQueryResult>) {
        queryStub.setDefaultResponse(response)
    }

    public func enqueueMetricQueryResponse(_ response: FakeResponse<MetricQueryResult>) {
        queryStub.enqueueResponse(response)
    }

    public func setMetricQueryHandler(_ handler: (@Sendable (MetricQuery) async throws -> MetricQueryResult)?) {
        queryStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        namesStub.resetRecordedCalls()
        queryStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchMetricNames(project: String?) async throws -> [MetricNameInfo] {
        let delay = serviceState.withLock { $0.delay }
        return try await namesStub.execute(project, fallbackDelay: delay)
    }

    public func fetchMetrics(_ query: MetricQuery) async throws -> MetricQueryResult {
        let delay = serviceState.withLock { $0.delay }
        return try await queryStub.execute(query, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
