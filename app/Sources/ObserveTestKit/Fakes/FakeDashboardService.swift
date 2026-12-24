// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``DashboardService`` supporting fixture payloads, empty
/// results, arbitrary ``ObserveError`` failures, controllable delays, cancellation, and call recording.
public final class FakeDashboardService: DashboardService, Sendable {
    public struct RecordRequest: Sendable, Hashable {
        public let name: String
        public let expectedRevision: Int64?

        public init(name: String, expectedRevision: Int64?) {
            self.name = name
            self.expectedRevision = expectedRevision
        }
    }

    public struct SubmissionRequest: Sendable, Hashable {
        public let name: String
        public let revision: Int64?
        public let document: Data
        public let isDryRun: Bool

        public init(name: String, revision: Int64?, document: Data, isDryRun: Bool) {
            self.name = name
            self.revision = revision
            self.document = document
            self.isDryRun = isDryRun
        }
    }

    public struct DeleteRequest: Sendable, Hashable {
        public let name: String

        public init(name: String) {
            self.name = name
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let listStub: FakeEndpointStub<Int, [DashboardSummary]>
    private let recordStub: FakeEndpointStub<RecordRequest, DashboardRecord>
    private let dryRunStub: FakeEndpointStub<SubmissionRequest, DashboardSubmissionOutcome>
    private let publishStub: FakeEndpointStub<SubmissionRequest, DashboardSubmissionOutcome>
    private let deleteStub: FakeEndpointStub<DeleteRequest, DashboardDeleteConfirmation>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        listResponse: FakeResponse<[DashboardSummary]> = .success([]),
        recordResponse: FakeResponse<DashboardRecord> = .failure(.notFound(message: "dashboard not found")),
        dryRunResponse: FakeResponse<DashboardSubmissionOutcome>? = nil,
        publishResponse: FakeResponse<DashboardSubmissionOutcome>? = nil,
        deleteResponse: FakeResponse<DashboardDeleteConfirmation>? = nil,
        delay: FakeDelay = .none
    ) {
        self.listStub = FakeEndpointStub(defaultResponse: listResponse)
        self.recordStub = FakeEndpointStub(defaultResponse: recordResponse)
        self.dryRunStub = FakeEndpointStub(
            defaultResponse: dryRunResponse
                ?? .success(Self.makeOutcome(name: "dashboard", revision: 1, isDryRun: true))
        )
        self.publishStub = FakeEndpointStub(
            defaultResponse: publishResponse
                ?? .success(Self.makeOutcome(name: "dashboard", revision: 1, isDryRun: false))
        )
        self.deleteStub = FakeEndpointStub(
            defaultResponse: deleteResponse ?? .success(DashboardDeleteConfirmation(name: "dashboard", deleted: true))
        )
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))

        configureDefaultWriteHandlers(
            hasCustomDryRun: dryRunResponse != nil,
            hasCustomPublish: publishResponse != nil,
            hasCustomDelete: deleteResponse != nil
        )
    }

    private func configureDefaultWriteHandlers(
        hasCustomDryRun: Bool,
        hasCustomPublish: Bool,
        hasCustomDelete: Bool
    ) {
        if !hasCustomDryRun {
            dryRunStub.setHandler { request in
                Self.makeOutcome(name: request.name, revision: (request.revision ?? 0) + 1, isDryRun: true)
            }
        }
        if !hasCustomPublish {
            publishStub.setHandler { request in
                Self.makeOutcome(name: request.name, revision: (request.revision ?? 0) + 1, isDryRun: false)
            }
        }
        if !hasCustomDelete {
            deleteStub.setHandler { request in
                DashboardDeleteConfirmation(name: request.name, deleted: true)
            }
        }
    }

    private static func makeOutcome(
        name: String,
        revision: Int64,
        isDryRun: Bool
    ) -> DashboardSubmissionOutcome {
        let timestamp = Date(timeIntervalSince1970: 1_765_200_000)
        return DashboardSubmissionOutcome(
            name: name,
            revision: revision,
            isDryRun: isDryRun,
            createdAt: timestamp,
            updatedAt: timestamp,
            updatedBy: "device:fake",
            diff: DashboardDiff()
        )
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
            deleteResponse: .failure(.notFound(message: "dashboard not found")),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all dashboard endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeDashboardService {
        FakeDashboardService(
            listResponse: .failure(error),
            recordResponse: .failure(error),
            dryRunResponse: .failure(error),
            publishResponse: .failure(error),
            deleteResponse: .failure(error),
            delay: delay
        )
    }

    public var listDashboardsCallCount: Int { listStub.callCount }
    public var getDashboardCallCount: Int { recordStub.callCount }
    public var dryRunDashboardCallCount: Int { dryRunStub.callCount }
    public var publishDashboardCallCount: Int { publishStub.callCount }
    public var deleteDashboardCallCount: Int { deleteStub.callCount }
    public var recordedRecordRequests: [RecordRequest] { recordStub.recordedInputs }
    public var recordedDryRunRequests: [SubmissionRequest] { dryRunStub.recordedInputs }
    public var recordedPublishRequests: [SubmissionRequest] { publishStub.recordedInputs }
    public var recordedDeleteRequests: [DeleteRequest] { deleteStub.recordedInputs }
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

    public func setDryRunResponse(_ response: FakeResponse<DashboardSubmissionOutcome>) {
        dryRunStub.setDefaultResponse(response)
    }

    public func enqueueDryRunResponse(_ response: FakeResponse<DashboardSubmissionOutcome>) {
        dryRunStub.enqueueResponse(response)
    }

    public func setDryRunHandler(
        _ handler: (@Sendable (SubmissionRequest) async throws -> DashboardSubmissionOutcome)?
    ) {
        dryRunStub.setHandler(handler)
    }

    public func setPublishResponse(_ response: FakeResponse<DashboardSubmissionOutcome>) {
        publishStub.setDefaultResponse(response)
    }

    public func enqueuePublishResponse(_ response: FakeResponse<DashboardSubmissionOutcome>) {
        publishStub.enqueueResponse(response)
    }

    public func setPublishHandler(
        _ handler: (@Sendable (SubmissionRequest) async throws -> DashboardSubmissionOutcome)?
    ) {
        publishStub.setHandler(handler)
    }

    public func setDeleteResponse(_ response: FakeResponse<DashboardDeleteConfirmation>) {
        deleteStub.setDefaultResponse(response)
    }

    public func enqueueDeleteResponse(_ response: FakeResponse<DashboardDeleteConfirmation>) {
        deleteStub.enqueueResponse(response)
    }

    public func setDeleteHandler(
        _ handler: (@Sendable (DeleteRequest) async throws -> DashboardDeleteConfirmation)?
    ) {
        deleteStub.setHandler(handler)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        listStub.resetRecordedCalls()
        recordStub.resetRecordedCalls()
        dryRunStub.resetRecordedCalls()
        publishStub.resetRecordedCalls()
        deleteStub.resetRecordedCalls()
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

    public func dryRunDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        let delay = serviceState.withLock { $0.delay }
        let request = SubmissionRequest(name: name, revision: revision, document: document, isDryRun: true)
        return try await dryRunStub.execute(request, fallbackDelay: delay)
    }

    public func publishDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        let delay = serviceState.withLock { $0.delay }
        let request = SubmissionRequest(name: name, revision: revision, document: document, isDryRun: false)
        return try await publishStub.execute(request, fallbackDelay: delay)
    }

    public func deleteDashboard(name: String) async throws -> DashboardDeleteConfirmation {
        let delay = serviceState.withLock { $0.delay }
        let request = DeleteRequest(name: name)
        return try await deleteStub.execute(request, fallbackDelay: delay)
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
