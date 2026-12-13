// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``TraceService`` supporting trace summary pages, contextual
/// trace facets, fixture bundles, empty traces, arbitrary ``ObserveError`` failures, controllable
/// delays, and exact call recording.
public final class FakeTraceService: TraceService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var facetsDelay: FakeDelay?
        var invalidateCacheCallCount: Int = 0
        var invalidateTraceListCachesCallCount: Int = 0
    }

    private let tracesStub: FakeEndpointStub<TraceSummaryQuery, TracePage>
    private let traceFacetsStub: FakeEndpointStub<TraceFacetQuery, TraceFacetsResult>
    private let serviceGraphStub: FakeEndpointStub<ServiceGraphQuery, ServiceGraph>
    private let traceStub: FakeEndpointStub<String, TraceBundle>
    private let transactionsStub: FakeEndpointStub<TransactionQuery, [TransactionRecord]>
    private let eventStub: FakeEndpointStub<String, EventRecord>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        tracesResponse: FakeResponse<TracePage> = .success(
            TracePage(traces: [], nextCursor: nil, hasMore: false)
        ),
        traceFacetsResponse: FakeResponse<TraceFacetsResult> = .success(
            TraceFacetsResult(
                from: Date(timeIntervalSince1970: 1_765_200_000),
                to: Date(timeIntervalSince1970: 1_765_203_600),
                matchingTraces: 0,
                fields: [],
                fieldsTruncated: false
            )
        ),
        serviceGraphResponse: FakeResponse<ServiceGraph> = .success(
            ServiceGraph(
                projectID: "1",
                from: Date(timeIntervalSince1970: 1_765_200_000),
                to: Date(timeIntervalSince1970: 1_765_203_600),
                edges: [],
                samplingUnknown: true,
                truncated: false,
                coverage: ServiceGraphCoverage(
                    scannedSpans: 0,
                    duplicates: 0,
                    invalidSpans: 0,
                    ambiguousSpans: 0,
                    orphans: 0,
                    ambiguousParents: 0,
                    missingService: 0,
                    sameService: 0,
                    scanTruncated: false,
                    edgesTruncated: false
                )
            )
        ),
        traceResponse: FakeResponse<TraceBundle> = .success(
            TraceBundle(traceID: "", transactions: [], logs: [], events: [])
        ),
        transactionsResponse: FakeResponse<[TransactionRecord]> = .success([]),
        eventResponse: FakeResponse<EventRecord> = .failure(.notFound(message: "Event not found.")),
        delay: FakeDelay = .none
    ) {
        self.tracesStub = FakeEndpointStub(defaultResponse: tracesResponse)
        self.traceFacetsStub = FakeEndpointStub(defaultResponse: traceFacetsResponse)
        self.serviceGraphStub = FakeEndpointStub(defaultResponse: serviceGraphResponse)
        self.traceStub = FakeEndpointStub(defaultResponse: traceResponse)
        self.transactionsStub = FakeEndpointStub(defaultResponse: transactionsResponse)
        self.eventStub = FakeEndpointStub(defaultResponse: eventResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated trace summary, facet, detail,
    /// transaction, and event fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeTraceService {
        FakeTraceService(
            tracesResponse: .success(try ObserveContractFixtures.populatedTraces()),
            traceFacetsResponse: .success(try ObserveContractFixtures.populatedTraceFacets()),
            serviceGraphResponse: .success(try ObserveContractFixtures.populatedServiceGraph()),
            traceResponse: .success(try ObserveContractFixtures.populatedTrace()),
            transactionsResponse: .success(try ObserveContractFixtures.populatedTransactions()),
            eventResponse: .success(try ObserveContractFixtures.populatedEvent()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with real server-captured empty trace summary, facet,
    /// and transaction fixtures alongside an empty trace bundle.
    public static func empty(delay: FakeDelay = .none) throws -> FakeTraceService {
        FakeTraceService(
            tracesResponse: .success(try ObserveContractFixtures.emptyTraces()),
            traceFacetsResponse: .success(try ObserveContractFixtures.emptyTraceFacets()),
            serviceGraphResponse: .success(try ObserveContractFixtures.emptyServiceGraph()),
            traceResponse: .success(
                TraceBundle(
                    traceID: "00000000000000000000000000000000",
                    transactions: [],
                    logs: [],
                    events: []
                )
            ),
            transactionsResponse: .success(try ObserveContractFixtures.emptyTransactions()),
            eventResponse: .failure(.notFound(message: "Event not found.")),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all trace endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeTraceService {
        FakeTraceService(
            tracesResponse: .failure(error),
            traceFacetsResponse: .failure(error),
            serviceGraphResponse: .failure(error),
            traceResponse: .failure(error),
            transactionsResponse: .failure(error),
            eventResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchTracesCallCount: Int { tracesStub.callCount }
    public var recordedTraceQueries: [TraceSummaryQuery] { tracesStub.recordedInputs }
    public var fetchTraceFacetsCallCount: Int { traceFacetsStub.callCount }
    public var recordedTraceFacetQueries: [TraceFacetQuery] { traceFacetsStub.recordedInputs }
    public var fetchServiceGraphCallCount: Int { serviceGraphStub.callCount }
    public var recordedServiceGraphQueries: [ServiceGraphQuery] { serviceGraphStub.recordedInputs }
    public var fetchTraceCallCount: Int { traceStub.callCount }
    public var recordedTraceIDs: [String] { traceStub.recordedInputs }
    public var fetchTransactionsCallCount: Int { transactionsStub.callCount }
    public var recordedTransactionQueries: [TransactionQuery] { transactionsStub.recordedInputs }
    public var fetchEventCallCount: Int { eventStub.callCount }
    public var recordedEventIDs: [String] { eventStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }
    public var invalidateTraceListCachesCallCount: Int {
        serviceState.withLock { $0.invalidateTraceListCachesCallCount }
    }

    public func setTracesResponse(_ response: FakeResponse<TracePage>) {
        tracesStub.setDefaultResponse(response)
    }

    public func enqueueTracesResponse(_ response: FakeResponse<TracePage>) {
        tracesStub.enqueueResponse(response)
    }

    public func setTracesHandler(_ handler: (@Sendable (TraceSummaryQuery) async throws -> TracePage)?) {
        tracesStub.setHandler(handler)
    }

    public func setTraceFacetsResponse(_ response: FakeResponse<TraceFacetsResult>) {
        traceFacetsStub.setDefaultResponse(response)
    }

    public func enqueueTraceFacetsResponse(_ response: FakeResponse<TraceFacetsResult>) {
        traceFacetsStub.enqueueResponse(response)
    }

    public func setTraceFacetsHandler(
        _ handler: (@Sendable (TraceFacetQuery) async throws -> TraceFacetsResult)?
    ) {
        traceFacetsStub.setHandler(handler)
    }

    public func setServiceGraphResponse(_ response: FakeResponse<ServiceGraph>) {
        serviceGraphStub.setDefaultResponse(response)
    }

    public func enqueueServiceGraphResponse(_ response: FakeResponse<ServiceGraph>) {
        serviceGraphStub.enqueueResponse(response)
    }

    public func setServiceGraphHandler(
        _ handler: (@Sendable (ServiceGraphQuery) async throws -> ServiceGraph)?
    ) {
        serviceGraphStub.setHandler(handler)
    }

    public func setTraceResponse(_ response: FakeResponse<TraceBundle>) {
        traceStub.setDefaultResponse(response)
    }

    public func enqueueTraceResponse(_ response: FakeResponse<TraceBundle>) {
        traceStub.enqueueResponse(response)
    }

    public func setTraceHandler(_ handler: (@Sendable (String) async throws -> TraceBundle)?) {
        traceStub.setHandler(handler)
    }

    public func setTransactionsResponse(_ response: FakeResponse<[TransactionRecord]>) {
        transactionsStub.setDefaultResponse(response)
    }

    public func enqueueTransactionsResponse(_ response: FakeResponse<[TransactionRecord]>) {
        transactionsStub.enqueueResponse(response)
    }

    public func setTransactionsHandler(
        _ handler: (@Sendable (TransactionQuery) async throws -> [TransactionRecord])?
    ) {
        transactionsStub.setHandler(handler)
    }

    public func setEventResponse(_ response: FakeResponse<EventRecord>) {
        eventStub.setDefaultResponse(response)
    }

    public func enqueueEventResponse(_ response: FakeResponse<EventRecord>) {
        eventStub.enqueueResponse(response)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func setFacetsDelay(_ delay: FakeDelay?) {
        serviceState.withLock { $0.facetsDelay = delay }
    }

    public func resetRecordedCalls() {
        tracesStub.resetRecordedCalls()
        traceFacetsStub.resetRecordedCalls()
        serviceGraphStub.resetRecordedCalls()
        traceStub.resetRecordedCalls()
        transactionsStub.resetRecordedCalls()
        eventStub.resetRecordedCalls()
        serviceState.withLock { state in
            state.invalidateCacheCallCount = 0
            state.invalidateTraceListCachesCallCount = 0
        }
    }

    public func fetchTraces(_ query: TraceSummaryQuery) async throws -> TracePage {
        let delay = serviceState.withLock { $0.delay }
        return try await tracesStub.execute(query, fallbackDelay: delay)
    }

    public func fetchTraceFacets(_ query: TraceFacetQuery) async throws -> TraceFacetsResult {
        let delay = serviceState.withLock { $0.facetsDelay ?? $0.delay }
        return try await traceFacetsStub.execute(query, fallbackDelay: delay)
    }

    public func fetchServiceGraph(_ query: ServiceGraphQuery) async throws -> ServiceGraph {
        let delay = serviceState.withLock { $0.delay }
        return try await serviceGraphStub.execute(query, fallbackDelay: delay)
    }

    public func fetchTrace(traceID: String) async throws -> TraceBundle {
        let delay = serviceState.withLock { $0.delay }
        return try await traceStub.execute(traceID, fallbackDelay: delay)
    }

    public func fetchTransactions(_ query: TransactionQuery) async throws -> [TransactionRecord] {
        let delay = serviceState.withLock { $0.delay }
        return try await transactionsStub.execute(query, fallbackDelay: delay)
    }

    public func fetchEvent(eventID: String) async throws -> EventRecord {
        let delay = serviceState.withLock { $0.delay }
        return try await eventStub.execute(eventID, fallbackDelay: delay)
    }

    public func invalidateTraceListCaches() async {
        serviceState.withLock { $0.invalidateTraceListCachesCallCount += 1 }
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
