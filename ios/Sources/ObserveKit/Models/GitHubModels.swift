// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// GitHub issue linked to an Observe issue group, returned inline on `IssueGroup.github_issues`
/// and by `POST /v1/issues/{group_id}/github-issue`.
public struct ObserveIssueGitHubLink: Sendable, Hashable, Identifiable {
    public let id: Int64
    public let groupID: String
    public let repo: String
    public let issueNumber: Int64
    public let htmlURL: URL
    public let title: String
    public let createdByLogin: String?
    public let createdAt: Date

    /// Canonical GitHub issue reference (`"owner/repo#123"`).
    public var reference: String {
        "\(repo)#\(issueNumber)"
    }

    /// Compact GitHub issue number badge (`"#123"`).
    public var shortNumberLabel: String {
        "#\(issueNumber)"
    }

    public init(
        id: Int64,
        groupID: String,
        repo: String,
        issueNumber: Int64,
        htmlURL: URL,
        title: String,
        createdByLogin: String? = nil,
        createdAt: Date
    ) {
        self.id = id
        self.groupID = groupID
        self.repo = repo
        self.issueNumber = issueNumber
        self.htmlURL = htmlURL
        self.title = title
        self.createdByLogin = createdByLogin
        self.createdAt = createdAt
    }
}

/// Server-level GitHub integration authentication mode reported by `GET /v1/integrations/github/status`.
public enum ObserveGitHubMode: String, Sendable, Hashable, CaseIterable, Codable {
    case app
    case pat
    case none
}

/// Non-secret GitHub integration status returned by `GET /v1/integrations/github/status`.
public struct ObserveGitHubStatus: Sendable, Hashable {
    public let mode: ObserveGitHubMode
    public let appConfigured: Bool
    public let connected: Bool
    public let appID: Int64?
    public let appSlug: String?
    public let appName: String?
    public let appHTMLURL: URL?
    public let userLogin: String?
    public let installationID: Int64?
    public let accountLogin: String?
    public let accountType: String?
    public let updatedAt: Date?

    /// `true` when the Observe server has a GitHub App or PAT configured (or an active connection)
    /// so operators can connect/link and file GitHub issues.
    public var isAvailableForFiling: Bool {
        appConfigured || mode == .pat || connected
    }

    /// `true` when the operator can start or renew an in-app GitHub App OAuth connection.
    public var canConnectViaOAuth: Bool {
        appConfigured && mode != .pat
    }

    /// `true` when an active OAuth connection can be disconnected by the operator.
    public var canDisconnect: Bool {
        connected && mode == .app
    }

    public init(
        mode: ObserveGitHubMode,
        appConfigured: Bool,
        connected: Bool,
        appID: Int64? = nil,
        appSlug: String? = nil,
        appName: String? = nil,
        appHTMLURL: URL? = nil,
        userLogin: String? = nil,
        installationID: Int64? = nil,
        accountLogin: String? = nil,
        accountType: String? = nil,
        updatedAt: Date? = nil
    ) {
        self.mode = mode
        self.appConfigured = appConfigured
        self.connected = connected
        self.appID = appID
        self.appSlug = appSlug
        self.appName = appName
        self.appHTMLURL = appHTMLURL
        self.userLogin = userLogin
        self.installationID = installationID
        self.accountLogin = accountLogin
        self.accountType = accountType
        self.updatedAt = updatedAt
    }
}

/// OAuth initiation mode accepted by `POST /v1/integrations/github/connect`.
public enum ObserveGitHubConnectMode: String, Sendable, Hashable, CaseIterable, Codable {
    case install
    case authorize
}

/// Ephemeral GitHub OAuth session returned by `POST /v1/integrations/github/connect`.
public struct ObserveGitHubConnectSession: Sendable, Hashable {
    public let authorizeURL: URL
    public let state: String
    public let mode: ObserveGitHubConnectMode
    public let expiresAt: Date

    public init(
        authorizeURL: URL,
        state: String,
        mode: ObserveGitHubConnectMode,
        expiresAt: Date
    ) {
        self.authorizeURL = authorizeURL
        self.state = state
        self.mode = mode
        self.expiresAt = expiresAt
    }
}

/// GitHub repository accessible to the connected integration returned by
/// `GET /v1/integrations/github/repositories`.
public struct ObserveGitHubRepository: Sendable, Hashable, Identifiable {
    public var id: String {
        fullName
    }

    public let fullName: String
    public let owner: String
    public let name: String
    public let isPrivate: Bool
    public let defaultBranch: String?
    public let htmlURL: URL?
    public let installationID: Int64?

    public init(
        fullName: String,
        owner: String,
        name: String,
        isPrivate: Bool,
        defaultBranch: String? = nil,
        htmlURL: URL? = nil,
        installationID: Int64? = nil
    ) {
        self.fullName = fullName
        self.owner = owner
        self.name = name
        self.isPrivate = isPrivate
        self.defaultBranch = defaultBranch
        self.htmlURL = htmlURL
        self.installationID = installationID
    }
}

/// Stored Observe-project-to-GitHub-repository binding returned by
/// `GET` / `PUT /v1/projects/{project}/github`.
public struct ObserveProjectGitHubLink: Sendable, Hashable, Identifiable {
    public var id: String {
        projectID
    }

    public let projectID: String
    public let repo: String
    public let installationID: Int64?
    public let defaultLabels: [String]
    public let defaultAssignees: [String]
    public let updatedAt: Date

    public init(
        projectID: String,
        repo: String,
        installationID: Int64? = nil,
        defaultLabels: [String] = [],
        defaultAssignees: [String] = [],
        updatedAt: Date
    ) {
        self.projectID = projectID
        self.repo = repo
        self.installationID = installationID
        self.defaultLabels = defaultLabels
        self.defaultAssignees = defaultAssignees
        self.updatedAt = updatedAt
    }
}

/// Request payload for binding an Observe project to a GitHub repository via
/// `PUT /v1/projects/{project}/github`.
public struct ObserveProjectGitHubLinkUpdate: Sendable, Hashable {
    public let repo: String
    public let installationID: Int64?
    public let defaultLabels: [String]?
    public let defaultAssignees: [String]?

    public init(
        repo: String,
        installationID: Int64? = nil,
        defaultLabels: [String]? = nil,
        defaultAssignees: [String]? = nil
    ) {
        self.repo = repo
        self.installationID = installationID
        self.defaultLabels = defaultLabels
        self.defaultAssignees = defaultAssignees
    }
}

/// Ordered section entry evaluated during diagnostic bundle assembly.
public struct ObserveDiagnosticBundleSection: Sendable, Hashable, Identifiable {
    public var id: String {
        key
    }

    public let key: String
    public let title: String
    public let included: Bool
    public let truncated: Bool
    public let itemCount: Int

    public init(
        key: String,
        title: String,
        included: Bool,
        truncated: Bool,
        itemCount: Int
    ) {
        self.key = key
        self.title = title
        self.included = included
        self.truncated = truncated
        self.itemCount = itemCount
    }
}

/// Scrubbed diagnostic preview returned by `GET /v1/issues/{group_id}/diagnostic-bundle`.
public struct ObserveDiagnosticBundlePreview: Sendable, Hashable {
    public let suggestedTitle: String
    public let markdown: String
    public let truncated: Bool
    public let markdownLength: Int
    public let maxMarkdownLength: Int
    public let sections: [ObserveDiagnosticBundleSection]
    public let redactionsApplied: Int
    public let projectSlug: String?
    public let generatedAt: Date

    public init(
        suggestedTitle: String,
        markdown: String,
        truncated: Bool,
        markdownLength: Int,
        maxMarkdownLength: Int,
        sections: [ObserveDiagnosticBundleSection],
        redactionsApplied: Int = 0,
        projectSlug: String? = nil,
        generatedAt: Date
    ) {
        self.suggestedTitle = suggestedTitle
        self.markdown = markdown
        self.truncated = truncated
        self.markdownLength = markdownLength
        self.maxMarkdownLength = maxMarkdownLength
        self.sections = sections
        self.redactionsApplied = redactionsApplied
        self.projectSlug = projectSlug
        self.generatedAt = generatedAt
    }
}

/// GitHub credential category used by the server when filing an issue.
public enum ObserveGitHubAuthKind: String, Sendable, Hashable, CaseIterable, Codable {
    case userOAuth = "user_oauth"
    case installation
    case pat
}

/// Request payload for filing a GitHub issue via `POST /v1/issues/{group_id}/github-issue`.
public struct ObserveCreateGitHubIssueRequest: Sendable, Hashable {
    public let repo: String?
    public let title: String?
    public let labels: [String]?
    public let assignees: [String]?
    public let additionalNotes: String?
    public let allowDuplicate: Bool

    public init(
        repo: String? = nil,
        title: String? = nil,
        labels: [String]? = nil,
        assignees: [String]? = nil,
        additionalNotes: String? = nil,
        allowDuplicate: Bool = false
    ) {
        self.repo = repo
        self.title = title
        self.labels = labels
        self.assignees = assignees
        self.additionalNotes = additionalNotes
        self.allowDuplicate = allowDuplicate
    }
}

/// Result returned by `POST /v1/issues/{group_id}/github-issue`.
public struct ObserveCreateGitHubIssueResult: Sendable, Hashable {
    public let link: ObserveIssueGitHubLink
    public let authKind: ObserveGitHubAuthKind
    public let truncated: Bool
    public let markdownLength: Int
    public let redactionsApplied: Int

    public init(
        link: ObserveIssueGitHubLink,
        authKind: ObserveGitHubAuthKind,
        truncated: Bool,
        markdownLength: Int,
        redactionsApplied: Int
    ) {
        self.link = link
        self.authKind = authKind
        self.truncated = truncated
        self.markdownLength = markdownLength
        self.redactionsApplied = redactionsApplied
    }
}
