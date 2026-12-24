// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Live ``GitHubIntegrationService`` backed directly by ``ObserveClient``.
///
/// GitHub integration status, OAuth state minting, repository inventory, and project link mutations
/// are marked `Cache-Control: no-store` by the server and are intentionally never cached.
public final class LiveGitHubIntegrationService: GitHubIntegrationService, Sendable {
    private let client: ObserveClient

    public init(client: ObserveClient) {
        self.client = client
    }

    public func fetchGitHubStatus() async throws -> ObserveGitHubStatus {
        try await client.fetchGitHubStatus()
    }

    public func startGitHubConnect(
        returnURI: String?,
        mode: ObserveGitHubConnectMode?
    ) async throws -> ObserveGitHubConnectSession {
        try await client.startGitHubConnect(returnURI: returnURI, mode: mode)
    }

    @discardableResult
    public func disconnectGitHub() async throws -> Bool {
        try await client.disconnectGitHub()
    }

    public func listGitHubRepositories() async throws -> [ObserveGitHubRepository] {
        try await client.listGitHubRepositories()
    }

    public func fetchProjectGitHubLink(project: String) async throws -> ObserveProjectGitHubLink {
        try await client.fetchProjectGitHubLink(project: project)
    }

    public func updateProjectGitHubLink(
        project: String,
        update: ObserveProjectGitHubLinkUpdate
    ) async throws -> ObserveProjectGitHubLink {
        try await client.updateProjectGitHubLink(project: project, update: update)
    }

    @discardableResult
    public func deleteProjectGitHubLink(project: String) async throws -> Bool {
        try await client.deleteProjectGitHubLink(project: project)
    }
}
