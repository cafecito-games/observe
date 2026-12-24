// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Hand-written `Sendable` fake for ``GitHubIntegrationService`` supporting arbitrary
/// ``ObserveError`` failures, controllable delays, and full parameter recording.
public final class FakeGitHubIntegrationService: GitHubIntegrationService, Sendable {
    public struct ConnectRequest: Sendable, Hashable {
        public let returnURI: String?
        public let mode: ObserveGitHubConnectMode?

        public init(returnURI: String?, mode: ObserveGitHubConnectMode?) {
            self.returnURI = returnURI
            self.mode = mode
        }
    }

    public struct UpdateProjectLinkRequest: Sendable, Hashable {
        public let project: String
        public let update: ObserveProjectGitHubLinkUpdate

        public init(project: String, update: ObserveProjectGitHubLinkUpdate) {
            self.project = project
            self.update = update
        }
    }

    private struct ServiceState: Sendable {
        var delay: FakeDelay = .none
    }

    private let statusStub: FakeEndpointStub<Void, ObserveGitHubStatus>
    private let connectStub: FakeEndpointStub<ConnectRequest, ObserveGitHubConnectSession>
    private let disconnectStub: FakeEndpointStub<Void, Bool>
    private let repositoriesStub: FakeEndpointStub<Void, [ObserveGitHubRepository]>
    private let fetchProjectLinkStub: FakeEndpointStub<String, ObserveProjectGitHubLink>
    private let updateProjectLinkStub: FakeEndpointStub<UpdateProjectLinkRequest, ObserveProjectGitHubLink>
    private let deleteProjectLinkStub: FakeEndpointStub<String, Bool>
    private let serviceState: OSAllocatedUnfairLock<ServiceState>

    public init(
        statusResponse: FakeResponse<ObserveGitHubStatus> = .success(
            ObserveContractFixtures.sampleGitHubStatus(mode: .none, appConfigured: false, connected: false)
        ),
        connectResponse: FakeResponse<ObserveGitHubConnectSession> = .success(
            ObserveContractFixtures.sampleGitHubConnectSession()
        ),
        disconnectResponse: FakeResponse<Bool> = .success(true),
        repositoriesResponse: FakeResponse<[ObserveGitHubRepository]> = .success([]),
        fetchProjectLinkResponse: FakeResponse<ObserveProjectGitHubLink> = .failure(
            .notFound(message: "Project GitHub link not found.")
        ),
        updateProjectLinkResponse: FakeResponse<ObserveProjectGitHubLink> = .success(
            ObserveContractFixtures.sampleProjectGitHubLink()
        ),
        deleteProjectLinkResponse: FakeResponse<Bool> = .success(true),
        delay: FakeDelay = .none
    ) {
        self.statusStub = FakeEndpointStub(defaultResponse: statusResponse)
        self.connectStub = FakeEndpointStub(defaultResponse: connectResponse)
        self.disconnectStub = FakeEndpointStub(defaultResponse: disconnectResponse)
        self.repositoriesStub = FakeEndpointStub(defaultResponse: repositoriesResponse)
        self.fetchProjectLinkStub = FakeEndpointStub(defaultResponse: fetchProjectLinkResponse)
        self.updateProjectLinkStub = FakeEndpointStub(defaultResponse: updateProjectLinkResponse)
        self.deleteProjectLinkStub = FakeEndpointStub(defaultResponse: deleteProjectLinkResponse)
        self.serviceState = OSAllocatedUnfairLock(initialState: ServiceState(delay: delay))
    }

    /// Creates a fake configured as a connected GitHub App with repositories and a linked project.
    public static func populated(delay: FakeDelay = .none) -> FakeGitHubIntegrationService {
        let fake = FakeGitHubIntegrationService(
            statusResponse: .success(ObserveContractFixtures.sampleGitHubStatus()),
            connectResponse: .success(ObserveContractFixtures.sampleGitHubConnectSession()),
            disconnectResponse: .success(true),
            repositoriesResponse: .success(ObserveContractFixtures.sampleGitHubRepositories()),
            fetchProjectLinkResponse: .success(ObserveContractFixtures.sampleProjectGitHubLink()),
            updateProjectLinkResponse: .success(ObserveContractFixtures.sampleProjectGitHubLink()),
            deleteProjectLinkResponse: .success(true),
            delay: delay
        )
        fake.setUpdateProjectLinkHandler { request in
            ObserveProjectGitHubLink(
                projectID: request.project,
                repo: request.update.repo,
                installationID: request.update.installationID,
                defaultLabels: request.update.defaultLabels ?? [],
                defaultAssignees: request.update.defaultAssignees ?? [],
                updatedAt: Date(timeIntervalSince1970: 1_765_108_900)
            )
        }
        return fake
    }

    /// Creates a fake configured as an unconfigured Observe server (`mode == .none`, `appConfigured == false`).
    public static func unconfigured(delay: FakeDelay = .none) -> FakeGitHubIntegrationService {
        FakeGitHubIntegrationService(
            statusResponse: .success(
                ObserveContractFixtures.sampleGitHubStatus(mode: .none, appConfigured: false, connected: false)
            ),
            connectResponse: .failure(.badRequest(statusCode: 409, message: "GitHub App is not configured.")),
            disconnectResponse: .success(false),
            repositoriesResponse: .failure(.badRequest(statusCode: 409, message: "GitHub is not connected.")),
            fetchProjectLinkResponse: .failure(.notFound(message: "Project GitHub link not found.")),
            updateProjectLinkResponse: .failure(.badRequest(statusCode: 409, message: "GitHub is not connected.")),
            deleteProjectLinkResponse: .success(false),
            delay: delay
        )
    }

    /// Creates a fake configured to fail with `error` across all GitHub integration endpoints.
    public static func failing(with error: ObserveError, delay: FakeDelay = .none) -> FakeGitHubIntegrationService {
        FakeGitHubIntegrationService(
            statusResponse: .failure(error),
            connectResponse: .failure(error),
            disconnectResponse: .failure(error),
            repositoriesResponse: .failure(error),
            fetchProjectLinkResponse: .failure(error),
            updateProjectLinkResponse: .failure(error),
            deleteProjectLinkResponse: .failure(error),
            delay: delay
        )
    }

    public var fetchStatusCallCount: Int { statusStub.callCount }
    public var startConnectCallCount: Int { connectStub.callCount }
    public var recordedConnectRequests: [ConnectRequest] { connectStub.recordedInputs }
    public var disconnectCallCount: Int { disconnectStub.callCount }
    public var listRepositoriesCallCount: Int { repositoriesStub.callCount }
    public var fetchProjectLinkCallCount: Int { fetchProjectLinkStub.callCount }
    public var recordedFetchProjectLinkProjects: [String] { fetchProjectLinkStub.recordedInputs }
    public var updateProjectLinkCallCount: Int { updateProjectLinkStub.callCount }
    public var recordedUpdateProjectLinks: [UpdateProjectLinkRequest] { updateProjectLinkStub.recordedInputs }
    public var deleteProjectLinkCallCount: Int { deleteProjectLinkStub.callCount }
    public var recordedDeleteProjectLinkProjects: [String] { deleteProjectLinkStub.recordedInputs }

    public func setStatusResponse(_ response: FakeResponse<ObserveGitHubStatus>) {
        statusStub.setDefaultResponse(response)
    }

    public func enqueueStatusResponse(_ response: FakeResponse<ObserveGitHubStatus>) {
        statusStub.enqueueResponse(response)
    }

    public func setConnectResponse(_ response: FakeResponse<ObserveGitHubConnectSession>) {
        connectStub.setDefaultResponse(response)
    }

    public func setDisconnectResponse(_ response: FakeResponse<Bool>) {
        disconnectStub.setDefaultResponse(response)
    }

    public func setRepositoriesResponse(_ response: FakeResponse<[ObserveGitHubRepository]>) {
        repositoriesStub.setDefaultResponse(response)
    }

    public func enqueueRepositoriesResponse(_ response: FakeResponse<[ObserveGitHubRepository]>) {
        repositoriesStub.enqueueResponse(response)
    }

    public func setFetchProjectLinkResponse(_ response: FakeResponse<ObserveProjectGitHubLink>) {
        fetchProjectLinkStub.setDefaultResponse(response)
    }

    public func enqueueFetchProjectLinkResponse(_ response: FakeResponse<ObserveProjectGitHubLink>) {
        fetchProjectLinkStub.enqueueResponse(response)
    }

    public func setFetchProjectLinkHandler(
        _ handler: (@Sendable (String) async throws -> ObserveProjectGitHubLink)?
    ) {
        fetchProjectLinkStub.setHandler(handler)
    }

    public func setUpdateProjectLinkResponse(_ response: FakeResponse<ObserveProjectGitHubLink>) {
        updateProjectLinkStub.setDefaultResponse(response)
    }

    public func setUpdateProjectLinkHandler(
        _ handler: (@Sendable (UpdateProjectLinkRequest) async throws -> ObserveProjectGitHubLink)?
    ) {
        updateProjectLinkStub.setHandler(handler)
    }

    public func setDeleteProjectLinkResponse(_ response: FakeResponse<Bool>) {
        deleteProjectLinkStub.setDefaultResponse(response)
    }

    public func setDelay(_ delay: FakeDelay) {
        serviceState.withLock { $0.delay = delay }
    }

    public func resetRecordedCalls() {
        statusStub.resetRecordedCalls()
        connectStub.resetRecordedCalls()
        disconnectStub.resetRecordedCalls()
        repositoriesStub.resetRecordedCalls()
        fetchProjectLinkStub.resetRecordedCalls()
        updateProjectLinkStub.resetRecordedCalls()
        deleteProjectLinkStub.resetRecordedCalls()
    }

    public func fetchGitHubStatus() async throws -> ObserveGitHubStatus {
        let delay = serviceState.withLock { $0.delay }
        return try await statusStub.execute((), fallbackDelay: delay)
    }

    public func startGitHubConnect(
        returnURI: String?,
        mode: ObserveGitHubConnectMode?
    ) async throws -> ObserveGitHubConnectSession {
        let delay = serviceState.withLock { $0.delay }
        return try await connectStub.execute(
            ConnectRequest(returnURI: returnURI, mode: mode),
            fallbackDelay: delay
        )
    }

    @discardableResult
    public func disconnectGitHub() async throws -> Bool {
        let delay = serviceState.withLock { $0.delay }
        return try await disconnectStub.execute((), fallbackDelay: delay)
    }

    public func listGitHubRepositories() async throws -> [ObserveGitHubRepository] {
        let delay = serviceState.withLock { $0.delay }
        return try await repositoriesStub.execute((), fallbackDelay: delay)
    }

    public func fetchProjectGitHubLink(project: String) async throws -> ObserveProjectGitHubLink {
        let delay = serviceState.withLock { $0.delay }
        return try await fetchProjectLinkStub.execute(project, fallbackDelay: delay)
    }

    public func updateProjectGitHubLink(
        project: String,
        update: ObserveProjectGitHubLinkUpdate
    ) async throws -> ObserveProjectGitHubLink {
        let delay = serviceState.withLock { $0.delay }
        return try await updateProjectLinkStub.execute(
            UpdateProjectLinkRequest(project: project, update: update),
            fallbackDelay: delay
        )
    }

    @discardableResult
    public func deleteProjectGitHubLink(project: String) async throws -> Bool {
        let delay = serviceState.withLock { $0.delay }
        return try await deleteProjectLinkStub.execute(project, fallbackDelay: delay)
    }
}
