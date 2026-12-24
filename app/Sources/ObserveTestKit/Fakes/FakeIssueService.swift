// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``IssueService`` supporting fixture payloads, empty results,
/// arbitrary ``ObserveError`` failures, controllable delays, and full parameter recording.
public final class FakeIssueService: IssueService, Sendable {
    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
        var invalidateCacheCallCount: Int = 0
    }

    private let issuesStub: FakeEndpointStub<IssueQuery, [IssueGroup]>
    private let detailStub: FakeEndpointStub<DetailRequest, IssueDetail>
    private let updateStatusStub: FakeEndpointStub<StatusUpdateRequest, IssueGroup>
    private let eventStub: FakeEndpointStub<String, EventRecord>
    private let attachmentStub: FakeEndpointStub<AttachmentRequest, AttachmentDownload>
    private let diagnosticBundleStub: FakeEndpointStub<DiagnosticBundleRequest, ObserveDiagnosticBundlePreview>
    private let createGitHubIssueStub: FakeEndpointStub<CreateGitHubIssueRecord, ObserveCreateGitHubIssueResult>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        issuesResponse: FakeResponse<[IssueGroup]> = .success([]),
        detailResponse: FakeResponse<IssueDetail> = .failure(.notFound(message: "Issue not found.")),
        updateStatusResponse: FakeResponse<IssueGroup> = .failure(.notFound(message: "Issue not found.")),
        eventResponse: FakeResponse<EventRecord> = .failure(.notFound(message: "Event not found.")),
        attachmentResponse: FakeResponse<AttachmentDownload> = .success(
            ObserveContractFixtures.emptyAttachmentDownload()
        ),
        diagnosticBundleResponse: FakeResponse<ObserveDiagnosticBundlePreview> = .success(
            ObserveContractFixtures.sampleDiagnosticBundlePreview()
        ),
        createGitHubIssueResponse: FakeResponse<ObserveCreateGitHubIssueResult> = .success(
            ObserveContractFixtures.sampleCreateGitHubIssueResult()
        ),
        delay: FakeDelay = .none
    ) {
        self.issuesStub = FakeEndpointStub(defaultResponse: issuesResponse)
        self.detailStub = FakeEndpointStub(defaultResponse: detailResponse)
        self.updateStatusStub = FakeEndpointStub(defaultResponse: updateStatusResponse)
        self.eventStub = FakeEndpointStub(defaultResponse: eventResponse)
        self.attachmentStub = FakeEndpointStub(defaultResponse: attachmentResponse)
        self.diagnosticBundleStub = FakeEndpointStub(defaultResponse: diagnosticBundleResponse)
        self.createGitHubIssueStub = FakeEndpointStub(defaultResponse: createGitHubIssueResponse)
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
            diagnosticBundleResponse: .success(
                ObserveContractFixtures.sampleDiagnosticBundlePreview(suggestedTitle: detail.issue.title)
            ),
            createGitHubIssueResponse: .success(
                ObserveContractFixtures.sampleCreateGitHubIssueResult(
                    groupID: detail.issue.groupID,
                    title: detail.issue.title
                )
            ),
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
                lastEnvironment: patched.lastEnvironment,
                gitHubIssues: patched.gitHubIssues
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
            diagnosticBundleResponse: .failure(.notFound(message: "Issue not found.")),
            createGitHubIssueResponse: .failure(.notFound(message: "Issue not found.")),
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
            diagnosticBundleResponse: .failure(error),
            createGitHubIssueResponse: .failure(error),
            delay: delay
        )
    }
}

extension FakeIssueService {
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

    public struct DiagnosticBundleRequest: Sendable, Hashable {
        public let groupID: String
        public let additionalNotes: String?

        public init(groupID: String, additionalNotes: String?) {
            self.groupID = groupID
            self.additionalNotes = additionalNotes
        }
    }

    public struct CreateGitHubIssueRecord: Sendable, Hashable {
        public let groupID: String
        public let request: ObserveCreateGitHubIssueRequest

        public init(groupID: String, request: ObserveCreateGitHubIssueRequest) {
            self.groupID = groupID
            self.request = request
        }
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
    public var fetchDiagnosticBundleCallCount: Int { diagnosticBundleStub.callCount }
    public var recordedDiagnosticBundleRequests: [DiagnosticBundleRequest] { diagnosticBundleStub.recordedInputs }
    public var createGitHubIssueCallCount: Int { createGitHubIssueStub.callCount }
    public var recordedCreateGitHubIssueRequests: [CreateGitHubIssueRecord] { createGitHubIssueStub.recordedInputs }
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

    public func setDiagnosticBundleResponse(_ response: FakeResponse<ObserveDiagnosticBundlePreview>) {
        diagnosticBundleStub.setDefaultResponse(response)
    }

    public func enqueueDiagnosticBundleResponse(_ response: FakeResponse<ObserveDiagnosticBundlePreview>) {
        diagnosticBundleStub.enqueueResponse(response)
    }

    public func setCreateGitHubIssueResponse(_ response: FakeResponse<ObserveCreateGitHubIssueResult>) {
        createGitHubIssueStub.setDefaultResponse(response)
    }

    public func enqueueCreateGitHubIssueResponse(_ response: FakeResponse<ObserveCreateGitHubIssueResult>) {
        createGitHubIssueStub.enqueueResponse(response)
    }

    public func setCreateGitHubIssueHandler(
        _ handler: (@Sendable (CreateGitHubIssueRecord) async throws -> ObserveCreateGitHubIssueResult)?
    ) {
        createGitHubIssueStub.setHandler(handler)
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
        diagnosticBundleStub.resetRecordedCalls()
        createGitHubIssueStub.resetRecordedCalls()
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

    public func fetchDiagnosticBundle(
        groupID: String,
        additionalNotes: String?
    ) async throws -> ObserveDiagnosticBundlePreview {
        let delay = serviceState.withLock { $0.delay }
        return try await diagnosticBundleStub.execute(
            DiagnosticBundleRequest(groupID: groupID, additionalNotes: additionalNotes),
            fallbackDelay: delay
        )
    }

    public func createGitHubIssue(
        groupID: String,
        request: ObserveCreateGitHubIssueRequest
    ) async throws -> ObserveCreateGitHubIssueResult {
        let delay = serviceState.withLock { $0.delay }
        return try await createGitHubIssueStub.execute(
            CreateGitHubIssueRecord(groupID: groupID, request: request),
            fallbackDelay: delay
        )
    }

    public func invalidateCache() async {
        serviceState.withLock { $0.invalidateCacheCallCount += 1 }
    }
}
