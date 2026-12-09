// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveContractFixtures {
    // MARK: - GitHub & Diagnostic Bundle Sample Fixtures

    public static func sampleGitHubStatus(
        mode: ObserveGitHubMode = .app,
        appConfigured: Bool = true,
        connected: Bool = true
    ) -> ObserveGitHubStatus {
        ObserveGitHubStatus(
            mode: mode,
            appConfigured: appConfigured,
            connected: connected,
            appID: appConfigured ? 4201 : nil,
            appSlug: appConfigured ? "observe-triage" : nil,
            appName: appConfigured ? "Observe" : nil,
            appHTMLURL: appConfigured ? URL(string: "https://github.com/apps/observe-triage") : nil,
            userLogin: connected && mode == .app ? "octocat" : nil,
            installationID: connected && mode == .app ? 9001 : nil,
            accountLogin: connected && mode == .app ? "cafecito-games" : nil,
            accountType: connected && mode == .app ? "Organization" : nil,
            updatedAt: Date(timeIntervalSince1970: 1_765_108_800)
        )
    }

    public static func sampleGitHubConnectSession() -> ObserveGitHubConnectSession {
        ObserveGitHubConnectSession(
            authorizeURL: URL(string: "https://github.com/apps/observe-triage/installations/new?state=state-token-1")!,
            state: "state-token-1",
            mode: .install,
            expiresAt: Date(timeIntervalSince1970: 1_765_109_400)
        )
    }

    public static func sampleGitHubRepositories() -> [ObserveGitHubRepository] {
        [
            ObserveGitHubRepository(
                fullName: "cafecito-games/game-server",
                owner: "cafecito-games",
                name: "game-server",
                isPrivate: true,
                defaultBranch: "main",
                htmlURL: URL(string: "https://github.com/cafecito-games/game-server"),
                installationID: 9001
            ),
            ObserveGitHubRepository(
                fullName: "cafecito-games/game-client",
                owner: "cafecito-games",
                name: "game-client",
                isPrivate: false,
                defaultBranch: "main",
                htmlURL: URL(string: "https://github.com/cafecito-games/game-client"),
                installationID: 9001
            ),
        ]
    }

    public static func sampleProjectGitHubLink(
        projectID: String = "1",
        repo: String = "cafecito-games/game-server"
    ) -> ObserveProjectGitHubLink {
        ObserveProjectGitHubLink(
            projectID: projectID,
            repo: repo,
            installationID: 9001,
            defaultLabels: ["bug", "observe"],
            defaultAssignees: [],
            updatedAt: Date(timeIntervalSince1970: 1_765_108_800)
        )
    }

    public static func sampleGitHubIssueLink(
        id: Int64 = 101,
        groupID: String = "grp_1",
        repo: String = "cafecito-games/game-server",
        issueNumber: Int64 = 42,
        title: String = "NullReferenceException in TickLoop"
    ) -> ObserveIssueGitHubLink {
        ObserveIssueGitHubLink(
            id: id,
            groupID: groupID,
            repo: repo,
            issueNumber: issueNumber,
            htmlURL: URL(string: "https://github.com/\(repo)/issues/\(issueNumber)")!,
            title: title,
            createdByLogin: "octocat",
            createdAt: Date(timeIntervalSince1970: 1_765_108_900)
        )
    }

    public static func sampleDiagnosticBundlePreview(
        suggestedTitle: String = "Error: NullReferenceException in TickLoop",
        truncated: Bool = false
    ) -> ObserveDiagnosticBundlePreview {
        ObserveDiagnosticBundlePreview(
            suggestedTitle: suggestedTitle,
            markdown: "## Summary\nDiagnostic bundle preview markdown.",
            truncated: truncated,
            markdownLength: 2_048,
            maxMarkdownLength: 65_536,
            sections: [
                ObserveDiagnosticBundleSection(
                    key: "stack_trace",
                    title: "Stack Trace",
                    included: true,
                    truncated: false,
                    itemCount: 5
                ),
                ObserveDiagnosticBundleSection(
                    key: "trace",
                    title: "Correlated Trace",
                    included: true,
                    truncated: false,
                    itemCount: 3
                ),
                ObserveDiagnosticBundleSection(
                    key: "logs",
                    title: "Correlated Logs",
                    included: true,
                    truncated: truncated,
                    itemCount: 12
                ),
                ObserveDiagnosticBundleSection(
                    key: "release_health",
                    title: "Release Health",
                    included: true,
                    truncated: false,
                    itemCount: 1
                ),
                ObserveDiagnosticBundleSection(
                    key: "attachments",
                    title: "Attachments & Feedback",
                    included: false,
                    truncated: false,
                    itemCount: 0
                ),
            ],
            redactionsApplied: 2,
            projectSlug: "game-server",
            generatedAt: Date(timeIntervalSince1970: 1_765_108_850)
        )
    }

    public static func sampleCreateGitHubIssueResult(
        groupID: String = "grp_1",
        repo: String = "cafecito-games/game-server",
        issueNumber: Int64 = 42,
        title: String = "Error: NullReferenceException in TickLoop"
    ) -> ObserveCreateGitHubIssueResult {
        ObserveCreateGitHubIssueResult(
            link: sampleGitHubIssueLink(
                groupID: groupID,
                repo: repo,
                issueNumber: issueNumber,
                title: title
            ),
            authKind: .userOAuth,
            truncated: false,
            markdownLength: 2_048,
            redactionsApplied: 2
        )
    }
}
