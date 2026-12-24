// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension ObserveClient {
    /// Fetches non-secret GitHub integration status (`GET /v1/integrations/github/status`).
    public func fetchGitHubStatus() async throws -> ObserveGitHubStatus {
        let dto = try await getGitHubStatusWire()
        return try performGitHubMapping { try DomainMapper.mapGitHubStatus(dto) }
    }

    /// Initiates a GitHub App installation or OAuth connection flow (`POST /v1/integrations/github/connect`).
    public func startGitHubConnect(
        returnURI: String? = nil,
        mode: ObserveGitHubConnectMode? = nil
    ) async throws -> ObserveGitHubConnectSession {
        let body = Components.Schemas.GitHubConnectRequest(
            mode: mode.map(DomainMapper.mapGitHubConnectModeToWire),
            return_uri: DomainMapper.optionalNonEmpty(returnURI)
        )
        let dto = try await postGitHubConnectWire(body: body)
        return try performGitHubMapping { try DomainMapper.mapGitHubConnectSession(dto) }
    }

    /// Idempotently disconnects the stored GitHub OAuth connection (`DELETE /v1/integrations/github/connection`).
    @discardableResult
    public func disconnectGitHub() async throws -> Bool {
        let dto = try await deleteGitHubConnectionWire()
        return dto.disconnected
    }

    /// Lists GitHub repositories accessible to the connected integration (`GET /v1/integrations/github/repositories`).
    public func listGitHubRepositories() async throws -> [ObserveGitHubRepository] {
        let dto = try await listGitHubRepositoriesWire()
        return try performGitHubMapping { try DomainMapper.mapGitHubRepositories(dto) }
    }

    /// Fetches the GitHub repository link configured for an Observe project (`GET /v1/projects/{project}/github`).
    public func fetchProjectGitHubLink(project: String) async throws -> ObserveProjectGitHubLink {
        let trimmedProject = try requireNonEmptyGitHubParameter(project, name: "project")
        let dto = try await getProjectGitHubLinkWire(project: trimmedProject)
        return try performGitHubMapping { try DomainMapper.mapProjectGitHubLink(dto) }
    }

    /// Binds an Observe project to a GitHub repository (`PUT /v1/projects/{project}/github`).
    public func updateProjectGitHubLink(
        project: String,
        update: ObserveProjectGitHubLinkUpdate
    ) async throws -> ObserveProjectGitHubLink {
        let trimmedProject = try requireNonEmptyGitHubParameter(project, name: "project")
        _ = try requireNonEmptyGitHubParameter(update.repo, name: "repo")
        let body = DomainMapper.mapProjectGitHubLinkUpdateToWire(update)
        let dto = try await putProjectGitHubLinkWire(project: trimmedProject, body: body)
        return try performGitHubMapping { try DomainMapper.mapProjectGitHubLink(dto) }
    }

    /// Removes the stored GitHub repository link for an Observe project (`DELETE /v1/projects/{project}/github`).
    @discardableResult
    public func deleteProjectGitHubLink(project: String) async throws -> Bool {
        let trimmedProject = try requireNonEmptyGitHubParameter(project, name: "project")
        let dto = try await deleteProjectGitHubLinkWire(project: trimmedProject)
        return dto.unlinked
    }

    /// Fetches a scrubbed diagnostic bundle preview for an issue (`GET /v1/issues/{group_id}/diagnostic-bundle`).
    public func fetchDiagnosticBundle(
        groupID: String,
        eventLimit: Int? = nil,
        includeLogs: Bool? = nil,
        includeAttachments: Bool? = nil,
        additionalNotes: String? = nil
    ) async throws -> ObserveDiagnosticBundlePreview {
        let trimmedGroupID = try requireNonEmptyGitHubParameter(groupID, name: "group_id")
        let query = Operations.getIssueDiagnosticBundle.Input.Query(
            event_limit: eventLimit.map(Int64.init),
            include_logs: includeLogs,
            include_attachments: includeAttachments,
            note: DomainMapper.optionalNonEmpty(additionalNotes)
        )
        let dto = try await getIssueDiagnosticBundleWire(groupID: trimmedGroupID, query: query)
        return try performGitHubMapping { try DomainMapper.mapDiagnosticBundlePreview(dto) }
    }

    /// Files a GitHub issue from an Observe issue group (`POST /v1/issues/{group_id}/github-issue`).
    public func createGitHubIssue(
        groupID: String,
        request: ObserveCreateGitHubIssueRequest = ObserveCreateGitHubIssueRequest()
    ) async throws -> ObserveCreateGitHubIssueResult {
        let trimmedGroupID = try requireNonEmptyGitHubParameter(groupID, name: "group_id")
        let body = DomainMapper.mapCreateGitHubIssueRequestToWire(request)
        let dto = try await createIssueGitHubIssueWire(groupID: trimmedGroupID, body: body)
        return try performGitHubMapping { try DomainMapper.mapCreateGitHubIssueResult(dto) }
    }

    private func requireNonEmptyGitHubParameter(_ rawValue: String, name: String) throws -> String {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "\(name) is required")
        }
        return trimmed
    }

    private func performGitHubMapping<T>(_ map: () throws -> T) throws -> T {
        do {
            return try map()
        } catch {
            throw ObserveError.classify(error)
        }
    }
}
