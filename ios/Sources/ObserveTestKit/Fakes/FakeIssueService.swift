// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``IssueService`` supporting fixture payloads, empty results,
/// arbitrary ``ObserveError`` failures, controllable delays, and full parameter recording.
public final class FakeIssueService: IssueService, Sendable {
    public struct DetailRequest: Sendable, Hashable {
        public let groupID: String
        public let eventLimit: Int?

        public init(groupID: String, eventLimit: Int?) {
            self.groupID = groupID
            self.eventLimit = eventLimit
        }
    }

    public struct StatusUpdateRequest: Sendable, Hashable {
        public let groupID: String
        public let status: IssueStatus

        public init(groupID: String, status: IssueStatus) {
            self.groupID = groupID
            self.status = status
        }
    }

    public struct AttachmentRequest: Sendable, Hashable {
        public let eventID: String
        public let name: String
        public let maxBytes: Int

        public init(eventID: String, name: String, maxBytes: Int) {
            self.eventID = eventID
            self.name = name
            self.maxBytes = maxBytes
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let issuesStub: FakeEndpointStub<IssueQuery, [IssueGroup]>
    private let detailStub: FakeEndpointStub<DetailRequest, IssueDetail>
    private let updateStatusStub: FakeEndpointStub<StatusUpdateRequest, IssueGroup>
    private let eventStub: FakeEndpointStub<String, EventRecord>
    private let attachmentStub: FakeEndpointStub<AttachmentRequest, AttachmentDownload>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        issuesResponse: FakeResponse<[IssueGroup]> = .success([]),
        detailResponse: FakeResponse<IssueDetail> = .failure(.notFound(message: "Issue not found.")),
        updateStatusResponse: FakeResponse<IssueGroup> = .failure(.notFound(message: "Issue not found.")),
        eventResponse: FakeResponse<EventRecord> = .failure(.notFound(message: "Event not found.")),
        attachmentResponse: FakeResponse<AttachmentDownload> = .success(
            ObserveContractFixtures.emptyAttachmentDownload()
        ),
        delay: FakeDelay = .none
    ) {
        self.issuesStub = FakeEndpointStub(defaultResponse: issuesResponse)
        self.detailStub = FakeEndpointStub(defaultResponse: detailResponse)
        self.updateStatusStub = FakeEndpointStub(defaultResponse: updateStatusResponse)
        self.eventStub = FakeEndpointStub(defaultResponse: eventResponse)
        self.attachmentStub = FakeEndpointStub(defaultResponse: attachmentResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake preloaded with real server-captured populated issue, detail, event, and attachment fixtures.
    public static func populated(delay: FakeDelay = .none) throws -> FakeIssueService {
        let issues = try ObserveContractFixtures.populatedIssues()
        let detail = try ObserveContractFixtures.populatedIssueDetail()
        let patched = try ObserveContractFixtures.populatedPatchedIssue()
        let event = try ObserveContractFixtures.populatedEvent()
        let fake = FakeIssueService(
            issuesResponse: .success(issues),
            detailResponse: .success(detail),
            updateStatusResponse: .success(patched),
            eventResponse: .success(event),
            attachmentResponse: .success(ObserveContractFixtures.populatedAttachmentDownload()),
            delay: delay
        )
        fake.setUpdateStatusHandler { request in
            IssueGroup(
                groupID: request.groupID,
                projectID: patched.projectID,
                status: request.status,
                level: patched.level,
                title: patched.title,
                culprit: patched.culprit,
                service: patched.service,
                firstSeen: patched.firstSeen,
                lastSeen: patched.lastSeen,
                eventCount: patched.eventCount,
                lastEventID: patched.lastEventID,
                lastRelease: patched.lastRelease,
                lastEnvironment: patched.lastEnvironment
            )
        }
        return fake
    }

    /// Creates a fake preloaded with real server-captured empty issue list and empty/not-found detail responses.
    public static func empty(delay: FakeDelay = .none) throws -> FakeIssueService {
        FakeIssueService(
            issuesResponse: .success(try ObserveContractFixtures.emptyIssues()),
            detailResponse: .failure(.notFound(message: "Issue not found.")),
            updateStatusResponse: .failure(.notFound(message: "Issue not found.")),
            eventResponse: .failure(.notFound(message: "Event not found.")),
            attachmentResponse: .success(ObserveContractFixtures.emptyAttachmentDownload()),
            delay: delay
        )
    }

    /// Creates a fake configured to throw `error` across all issue endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeIssueService {
        FakeIssueService(
            issuesResponse: .failure(error),
            detailResponse: .failure(error),
            updateStatusResponse: .failure(error),
            eventResponse: .failure(error),
            attachmentResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchIssuesCallCount: Int { issuesStub.callCount }
    public var recordedIssueQueries: [IssueQuery] { issuesStub.recordedInputs }
    public var fetchIssueDetailCallCount: Int { detailStub.callCount }
    public var recordedDetailRequests: [DetailRequest] { detailStub.recordedInputs }
    public var updateIssueStatusCallCount: Int { updateStatusStub.callCount }
    public var recordedStatusUpdates: [StatusUpdateRequest] { updateStatusStub.recordedInputs }
    public var fetchEventCallCount: Int { eventStub.callCount }
    public var recordedEventIDs: [String] { eventStub.recordedInputs }
    public var downloadAttachmentCallCount: Int { attachmentStub.callCount }
    public var recordedAttachmentRequests: [AttachmentRequest] { attachmentStub.recordedInputs }
    public var invalidateCacheCallCount: Int { serviceState.withLock { $0.invalidateCacheCallCount } }

    public func setIssuesResponse(_ response: FakeResponse<[IssueGroup]>) {
        issuesStub.setDefaultResponse(response)
    }

    public func enqueueIssuesResponse(_ response: FakeResponse<[IssueGroup]>) {
        issuesStub.enqueueResponse(response)
    }

    public func setIssuesHandler(_ handler: (@Sendable (IssueQuery) async throws -> [IssueGroup])?) {
        issuesStub.setHandler(handler)
    }

    public func setDetailResponse(_ response: FakeResponse<IssueDetail>) {
        detailStub.setDefaultResponse(response)
    }

    public func enqueueDetailResponse(_ response: FakeResponse<IssueDetail>) {
        detailStub.enqueueResponse(response)
    }

    public func setDetailHandler(_ handler: (@Sendable (DetailRequest) async throws -> IssueDetail)?) {
        detailStub.setHandler(handler)
    }

    public func setUpdateStatusResponse(_ response: FakeResponse<IssueGroup>) {
        updateStatusStub.setDefaultResponse(response)
    }

    public func enqueueUpdateStatusResponse(_ response: FakeResponse<IssueGroup>) {
        updateStatusStub.enqueueResponse(response)
    }

    public func setUpdateStatusHandler(_ handler: (@Sendable (StatusUpdateRequest) async throws -> IssueGroup)?) {
        updateStatusStub.setHandler(handler)
    }

    public func setEventResponse(_ response: FakeResponse<EventRecord>) {
        eventStub.setDefaultResponse(response)
    }

    public func enqueueEventResponse(_ response: FakeResponse<EventRecord>) {
        eventStub.enqueueResponse(response)
    }

    public func setAttachmentResponse(_ response: FakeResponse<AttachmentDownload>) {
        attachmentStub.setDefaultResponse(response)
    }

    public func enqueueAttachmentResponse(_ response: FakeResponse<AttachmentDownload>) {
        attachmentStub.enqueueResponse(response)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        issuesStub.resetRecordedCalls()
        detailStub.resetRecordedCalls()
        updateStatusStub.resetRecordedCalls()
        eventStub.resetRecordedCalls()
        attachmentStub.resetRecordedCalls()
        serviceState.withLock { $0.invalidateCacheCallCount = 0 }
    }

    public func fetchIssues(_ query: IssueQuery) async throws -> [IssueGroup] {
        let delay = serviceState.withLock { $0.delay }
        return try await issuesStub.execute(query, fallbackDelay: delay)
    }

    public func fetchIssueDetail(groupID: String, eventLimit: Int?) async throws -> IssueDetail {
        let delay = serviceState.withLock { $0.delay }
        return try await detailStub.execute(
            DetailRequest(groupID: groupID, eventLimit: eventLimit),
            fallbackDelay: delay
        )
    }

    public func updateIssueStatus(groupID: String, status: IssueStatus) async throws -> IssueGroup {
        let delay = serviceState.withLock { $0.delay }
        return try await updateStatusStub.execute(
            StatusUpdateRequest(groupID: groupID, status: status),
            fallbackDelay: delay
        )
    }

    public func fetchEvent(eventID: String) async throws -> EventRecord {
        let delay = serviceState.withLock { $0.delay }
        return try await eventStub.execute(eventID, fallbackDelay: delay)
    }

    public func downloadAttachment(
        eventID: String,
        name: String,
        maxBytes: Int
    ) async throws -> AttachmentDownload {
        let delay = serviceState.withLock { $0.delay }
        return try await attachmentStub.execute(
            AttachmentRequest(eventID: eventID, name: name, maxBytes: maxBytes),
            fallbackDelay: delay
        )
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
