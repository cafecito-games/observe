// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``TraceService`` supporting fixture bundles, empty traces,
/// arbitrary ``ObserveError`` failures, controllable delays, and call recording.
public final class FakeTraceService: TraceService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let traceStub: FakeEndpointStub<String, TraceBundle>
    private let transactionsStub: FakeEndpointStub<TransactionQuery, [TransactionRecord]>
    private let eventStub: FakeEndpointStub<String, EventRecord>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        traceResponse: FakeResponse<TraceBundle> = .success(
            TraceBundle(traceID: "", transactions: [], logs: [], events: [])
        ),
        transactionsResponse: FakeResponse<[TransactionRecord]> = .success([]),
        eventResponse: FakeResponse<EventRecord> = .failure(.notFound(message: "Event not found.")),
        delay: FakeDelay = .none
    ) {
        self.traceStub = FakeEndpointStub(defaultResponse: traceResponse)
        self.transactionsStub = FakeEndpointStub(defaultResponse: transactionsResponse)
        self.eventStub = FakeEndpointStub(defaultResponse: eventResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated trace, transaction, and event fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeTraceService {
        FakeTraceService(
            traceResponse: .success(try ObserveContractFixtures.populatedTrace()),
            transactionsResponse: .success(try ObserveContractFixtures.populatedTransactions()),
            eventResponse: .success(try ObserveContractFixtures.populatedEvent()),
            delay: delay
        )
    }

    /// Creates a fake preloaded with real server-captured empty trace and empty transaction fixtures.
    public static func empty(delay: FakeDelay = .none) throws -> FakeTraceService {
        FakeTraceService(
            traceResponse: .success(try ObserveContractFixtures.emptyTrace()),
            transactionsResponse: .success(try ObserveContractFixtures.emptyTransactions()),
            eventResponse: .failure(.notFound(message: "Event not found.")),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all trace endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeTraceService {
        FakeTraceService(
            traceResponse: .failure(error),
            transactionsResponse: .failure(error),
            eventResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchTraceCallCount: Int { traceStub.callCount }
    public var recordedTraceIDs: [String] { traceStub.recordedInputs }
    public var fetchTransactionsCallCount: Int { transactionsStub.callCount }
    public var recordedTransactionQueries: [TransactionQuery] { transactionsStub.recordedInputs }
    public var fetchEventCallCount: Int { eventStub.callCount }
    public var recordedEventIDs: [String] { eventStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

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

    public func setTransactionsHandler(_ handler: (@Sendable (TransactionQuery) async throws -> [TransactionRecord])?) {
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

    public func resetRecordedCalls() {
        traceStub.resetRecordedCalls()
        transactionsStub.resetRecordedCalls()
        eventStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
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

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
