// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - GitHub Integration & Issue Filing

    internal static func mapIssueGitHubLink(
        _ dto: Components.Schemas.IssueGitHubLink
    ) throws -> ObserveIssueGitHubLink {
        ObserveIssueGitHubLink(
            id: try requirePositive(dto.id, typeName: "IssueGitHubLink", field: "id"),
            groupID: try requireNonEmpty(dto.group_id, typeName: "IssueGitHubLink", field: "group_id"),
            repo: try requireNonEmpty(dto.repo, typeName: "IssueGitHubLink", field: "repo"),
            issueNumber: try requirePositive(dto.issue_number, typeName: "IssueGitHubLink", field: "issue_number"),
            htmlURL: try requireHTTPURL(dto.html_url, typeName: "IssueGitHubLink", field: "html_url"),
            title: try requireNonEmpty(dto.title, typeName: "IssueGitHubLink", field: "title"),
            createdByLogin: optionalNonEmpty(dto.created_by_login),
            createdAt: dto.created_at
        )
    }

    internal static func mapGitHubMode(
        _ dto: Components.Schemas.GitHubStatus.modePayload
    ) -> ObserveGitHubMode {
        switch dto {
        case .app:
            return .app
        case .pat:
            return .pat
        case .none:
            return .none
        }
    }

    internal static func mapGitHubStatus(
        _ dto: Components.Schemas.GitHubStatus
    ) throws -> ObserveGitHubStatus {
        ObserveGitHubStatus(
            mode: mapGitHubMode(dto.mode),
            appConfigured: dto.app_configured,
            connected: dto.connected,
            appID: try optionalPositiveID(dto.app_id, typeName: "GitHubStatus", field: "app_id"),
            appSlug: optionalNonEmpty(dto.app_slug),
            appName: optionalNonEmpty(dto.app_name),
            appHTMLURL: try optionalHTTPURL(dto.app_html_url, typeName: "GitHubStatus", field: "app_html_url"),
            userLogin: optionalNonEmpty(dto.user_login),
            installationID: try optionalPositiveID(
                dto.installation_id,
                typeName: "GitHubStatus",
                field: "installation_id"
            ),
            accountLogin: optionalNonEmpty(dto.account_login),
            accountType: optionalNonEmpty(dto.account_type),
            updatedAt: dto.updated_at
        )
    }

    internal static func mapGitHubConnectModeToWire(
        _ mode: ObserveGitHubConnectMode
    ) -> Components.Schemas.GitHubConnectRequest.modePayload {
        switch mode {
        case .install:
            return .install
        case .authorize:
            return .authorize
        }
    }

    internal static func mapGitHubConnectMode(
        _ dto: Components.Schemas.GitHubConnectResponse.modePayload
    ) -> ObserveGitHubConnectMode {
        switch dto {
        case .install:
            return .install
        case .authorize:
            return .authorize
        }
    }

    internal static func mapGitHubConnectSession(
        _ dto: Components.Schemas.GitHubConnectResponse
    ) throws -> ObserveGitHubConnectSession {
        ObserveGitHubConnectSession(
            authorizeURL: try requireHTTPURL(
                dto.authorize_url,
                typeName: "GitHubConnectResponse",
                field: "authorize_url"
            ),
            state: try requireNonEmpty(dto.state, typeName: "GitHubConnectResponse", field: "state"),
            mode: mapGitHubConnectMode(dto.mode),
            expiresAt: dto.expires_at
        )
    }

    internal static func mapGitHubRepository(
        _ dto: Components.Schemas.GitHubRepository
    ) throws -> ObserveGitHubRepository {
        ObserveGitHubRepository(
            fullName: try requireNonEmpty(dto.full_name, typeName: "GitHubRepository", field: "full_name"),
            owner: try requireNonEmpty(dto.owner, typeName: "GitHubRepository", field: "owner"),
            name: try requireNonEmpty(dto.name, typeName: "GitHubRepository", field: "name"),
            isPrivate: dto._private,
            defaultBranch: optionalNonEmpty(dto.default_branch),
            htmlURL: try optionalHTTPURL(dto.html_url, typeName: "GitHubRepository", field: "html_url"),
            installationID: try optionalPositiveID(
                dto.installation_id,
                typeName: "GitHubRepository",
                field: "installation_id"
            )
        )
    }

    internal static func mapGitHubRepositories(
        _ dto: Components.Schemas.GithubRepositoryListResponse
    ) throws -> [ObserveGitHubRepository] {
        try dto.repositories.map(mapGitHubRepository)
    }

    internal static func mapProjectGitHubLink(
        _ dto: Components.Schemas.ProjectGitHubLink
    ) throws -> ObserveProjectGitHubLink {
        ObserveProjectGitHubLink(
            projectID: try requireNonEmpty(dto.project_id, typeName: "ProjectGitHubLink", field: "project_id"),
            repo: try requireNonEmpty(dto.repo, typeName: "ProjectGitHubLink", field: "repo"),
            installationID: try optionalPositiveID(
                dto.installation_id,
                typeName: "ProjectGitHubLink",
                field: "installation_id"
            ),
            defaultLabels: dto.default_labels,
            defaultAssignees: dto.default_assignees,
            updatedAt: dto.updated_at
        )
    }

    internal static func mapProjectGitHubLinkUpdateToWire(
        _ update: ObserveProjectGitHubLinkUpdate
    ) -> Components.Schemas.ProjectGitHubLinkRequest {
        Components.Schemas.ProjectGitHubLinkRequest(
            default_assignees: update.defaultAssignees,
            default_labels: update.defaultLabels,
            installation_id: update.installationID,
            repo: update.repo.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }

    internal static func mapDiagnosticBundleSection(
        _ dto: Components.Schemas.DiagnosticBundleSection
    ) throws -> ObserveDiagnosticBundleSection {
        ObserveDiagnosticBundleSection(
            key: try requireNonEmpty(dto.key, typeName: "DiagnosticBundleSection", field: "key"),
            title: try requireNonEmpty(dto.title, typeName: "DiagnosticBundleSection", field: "title"),
            included: dto.included,
            truncated: dto.truncated,
            itemCount: try requireNonNegativeInt(
                dto.item_count,
                typeName: "DiagnosticBundleSection",
                field: "item_count"
            )
        )
    }

    internal static func mapDiagnosticBundlePreview(
        _ dto: Components.Schemas.IssueDiagnosticBundle
    ) throws -> ObserveDiagnosticBundlePreview {
        ObserveDiagnosticBundlePreview(
            suggestedTitle: try requireNonEmpty(
                dto.suggested_title,
                typeName: "IssueDiagnosticBundle",
                field: "suggested_title"
            ),
            markdown: dto.markdown,
            truncated: dto.truncated,
            markdownLength: try requireNonNegativeInt(
                dto.markdown_length,
                typeName: "IssueDiagnosticBundle",
                field: "markdown_length"
            ),
            maxMarkdownLength: try requireNonNegativeInt(
                dto.max_markdown_length,
                typeName: "IssueDiagnosticBundle",
                field: "max_markdown_length"
            ),
            sections: try dto.sections.map(mapDiagnosticBundleSection),
            redactionsApplied: try requireNonNegativeInt(
                dto.bundle.redactions_applied,
                typeName: "IssueDiagnosticBundle",
                field: "bundle.redactions_applied"
            ),
            projectSlug: optionalNonEmpty(dto.bundle.project_slug),
            generatedAt: dto.bundle.generated_at
        )
    }

    internal static func mapGitHubAuthKind(
        _ dto: Components.Schemas.CreateIssueGitHubIssueResponse.auth_kindPayload
    ) -> ObserveGitHubAuthKind {
        switch dto {
        case .user_oauth:
            return .userOAuth
        case .installation:
            return .installation
        case .pat:
            return .pat
        }
    }

    internal static func mapCreateGitHubIssueRequestToWire(
        _ request: ObserveCreateGitHubIssueRequest
    ) -> Components.Schemas.CreateIssueGitHubIssueRequest {
        Components.Schemas.CreateIssueGitHubIssueRequest(
            additional_notes: optionalNonEmpty(request.additionalNotes),
            allow_duplicate: request.allowDuplicate ? true : nil,
            assignees: request.assignees,
            labels: request.labels,
            repo: optionalNonEmpty(request.repo),
            title: optionalNonEmpty(request.title)
        )
    }

    internal static func mapCreateGitHubIssueResult(
        _ dto: Components.Schemas.CreateIssueGitHubIssueResponse
    ) throws -> ObserveCreateGitHubIssueResult {
        let link = ObserveIssueGitHubLink(
            id: try requirePositive(dto.id, typeName: "CreateIssueGitHubIssueResponse", field: "id"),
            groupID: try requireNonEmpty(dto.group_id, typeName: "CreateIssueGitHubIssueResponse", field: "group_id"),
            repo: try requireNonEmpty(dto.repo, typeName: "CreateIssueGitHubIssueResponse", field: "repo"),
            issueNumber: try requirePositive(
                dto.issue_number,
                typeName: "CreateIssueGitHubIssueResponse",
                field: "issue_number"
            ),
            htmlURL: try requireHTTPURL(
                dto.html_url,
                typeName: "CreateIssueGitHubIssueResponse",
                field: "html_url"
            ),
            title: try requireNonEmpty(dto.title, typeName: "CreateIssueGitHubIssueResponse", field: "title"),
            createdByLogin: optionalNonEmpty(dto.created_by_login),
            createdAt: dto.created_at
        )
        return ObserveCreateGitHubIssueResult(
            link: link,
            authKind: mapGitHubAuthKind(dto.auth_kind),
            truncated: dto.truncated,
            markdownLength: try requireNonNegativeInt(
                dto.markdown_length,
                typeName: "CreateIssueGitHubIssueResponse",
                field: "markdown_length"
            ),
            redactionsApplied: try requireNonNegativeInt(
                dto.redactions_applied,
                typeName: "CreateIssueGitHubIssueResponse",
                field: "redactions_applied"
            )
        )
    }

    // MARK: - URL Validation Helpers

    internal static func requireHTTPURL(
        _ rawValue: String?,
        typeName: String,
        field: String
    ) throws -> URL {
        let trimmed = try requireNonEmpty(rawValue, typeName: typeName, field: field)
        guard
            let url = URL(string: trimmed),
            let scheme = url.scheme?.lowercased(),
            scheme == "https" || scheme == "http",
            let host = url.host,
            !host.isEmpty
        else {
            throw MappingError(
                typeName: typeName,
                field: field,
                reason: "expected valid http or https URL (got '\(trimmed)')"
            )
        }
        return url
    }

    internal static func optionalHTTPURL(
        _ rawValue: String?,
        typeName: String,
        field: String
    ) throws -> URL? {
        guard let trimmed = optionalNonEmpty(rawValue) else {
            return nil
        }
        return try requireHTTPURL(trimmed, typeName: typeName, field: field)
    }
}
