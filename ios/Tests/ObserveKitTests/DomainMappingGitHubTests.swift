// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Domain Mapping — GitHub Integration & Diagnostic Bundles")
struct DomainMappingGitHubTests {
    @Test("Maps IssueGroup.github_issues and ProjectSummary GitHub fields cleanly")
    func mapsIssueLinksAndProjects() throws {
        let issue = try ObserveWireDecoder.decodeIssueGroup(from: Data(GitHubMappingPayloads.issueWithLinkJSON.utf8))
        #expect(issue.gitHubIssues.count == 1)
        let link = try #require(issue.gitHubIssues.first)
        #expect(link.id == 55)
        #expect(link.groupID == "grp_gh_1")
        #expect(link.repo == "cafecito-games/game-server")
        #expect(link.issueNumber == 123)
        #expect(link.reference == "cafecito-games/game-server#123")
        #expect(link.shortNumberLabel == "#123")
        #expect(link.htmlURL.absoluteString == "https://github.com/cafecito-games/game-server/issues/123")
        #expect(link.createdByLogin == "octocat")

        let projects = try ObserveWireDecoder.decodeProjects(from: Data(GitHubMappingPayloads.projectsJSON.utf8))
        #expect(projects.count == 2)
        #expect(projects[0].gitHubRepo == "cafecito-games/game-server")
        #expect(projects[0].gitHubConfigured)
        #expect(projects[1].gitHubRepo == nil)
        #expect(!projects[1].gitHubConfigured)
    }

    @Test("Maps GitHubStatus across app, pat, and unconfigured server modes")
    func mapsGitHubStatusModes() throws {
        let connectedApp = try ObserveWireDecoder.decodeGitHubStatus(
            from: Data(GitHubMappingPayloads.connectedAppStatusJSON.utf8)
        )
        #expect(connectedApp.mode == .app)
        #expect(connectedApp.appConfigured)
        #expect(connectedApp.connected)
        #expect(connectedApp.isAvailableForFiling)
        #expect(connectedApp.canConnectViaOAuth)
        #expect(connectedApp.canDisconnect)
        #expect(connectedApp.userLogin == "octocat")
        #expect(connectedApp.accountLogin == "cafecito-games")
        #expect(connectedApp.installationID == 9001)

        let patStatus = try ObserveWireDecoder.decodeGitHubStatus(
            from: Data(#"{"mode":"pat","app_configured":false,"connected":true}"#.utf8)
        )
        #expect(patStatus.mode == .pat)
        #expect(patStatus.isAvailableForFiling)
        #expect(!patStatus.canConnectViaOAuth)
        #expect(!patStatus.canDisconnect)

        let noneStatus = try ObserveWireDecoder.decodeGitHubStatus(
            from: Data(#"{"mode":"none","app_configured":false,"connected":false}"#.utf8)
        )
        #expect(noneStatus.mode == .none)
        #expect(!noneStatus.isAvailableForFiling)
        #expect(!noneStatus.canConnectViaOAuth)
        #expect(!noneStatus.canDisconnect)
    }

    @Test("Maps connect session, repositories, and project link responses")
    func mapsGitHubConnectReposAndProjectLink() throws {
        let connectSession = try ObserveWireDecoder.decodeGitHubConnectSession(
            from: Data(GitHubMappingPayloads.connectJSON.utf8)
        )
        #expect(connectSession.mode == .install)
        #expect(connectSession.state == "abc")
        #expect(connectSession.authorizeURL.host == "github.com")

        let repos = try ObserveWireDecoder.decodeGitHubRepositories(
            from: Data(GitHubMappingPayloads.reposJSON.utf8)
        )
        #expect(repos.count == 1)
        #expect(repos[0].fullName == "cafecito-games/observe")
        #expect(repos[0].isPrivate)
        #expect(repos[0].installationID == 9001)

        let link = try ObserveWireDecoder.decodeProjectGitHubLink(
            from: Data(GitHubMappingPayloads.projectLinkJSON.utf8)
        )
        #expect(link.projectID == "1")
        #expect(link.repo == "cafecito-games/observe")
        #expect(link.defaultLabels == ["bug", "observe"])
        #expect(link.defaultAssignees == ["octocat"])
    }

    @Test("Maps diagnostic preview, filing result, and rejects malformed GitHub URLs")
    func mapsDiagnosticPreviewFilingResultAndRejectsBadURL() throws {
        let preview = try ObserveWireDecoder.decodeDiagnosticBundlePreview(
            from: Data(GitHubMappingPayloads.previewJSON.utf8)
        )
        #expect(preview.suggestedTitle == "Error: TickLoop crash")
        #expect(preview.truncated)
        #expect(preview.markdownLength == 4096)
        #expect(preview.redactionsApplied == 3)
        #expect(preview.projectSlug == "game-server")
        #expect(preview.sections.count == 2)
        #expect(preview.sections[1].truncated)

        let filed = try ObserveWireDecoder.decodeCreateGitHubIssueResult(
            from: Data(GitHubMappingPayloads.createResultJSON.utf8)
        )
        #expect(filed.link.reference == "cafecito-games/observe#99")
        #expect(filed.authKind == .userOAuth)
        #expect(!filed.truncated)
        #expect(filed.redactionsApplied == 1)

        MappingTestAssertions.expectMappingFailure(type: "CreateIssueGitHubIssueResponse", field: "html_url") {
            try ObserveWireDecoder.decodeCreateGitHubIssueResult(
                from: Data(GitHubMappingPayloads.badURLCreateResultJSON.utf8)
            )
        }
    }
}

private enum GitHubMappingPayloads {
    static let issueWithLinkJSON = #"""
        {
          "group_id": "grp_gh_1",
          "project_id": "1",
          "status": "unresolved",
          "level": "error",
          "title": "NullReferenceException in TickLoop",
          "first_seen": "2026-12-07T10:00:00Z",
          "last_seen": "2026-12-07T12:00:00Z",
          "event_count": 14,
          "last_event_id": "evt_14",
          "github_issues": [
            {
              "id": 55,
              "group_id": "grp_gh_1",
              "repo": "cafecito-games/game-server",
              "issue_number": 123,
              "html_url": "https://github.com/cafecito-games/game-server/issues/123",
              "title": "Error: NullReferenceException in TickLoop",
              "created_by_login": "octocat",
              "created_at": "2026-12-07T12:05:00Z"
            }
          ]
        }
        """#

    static let projectsJSON = #"""
        {
          "projects": [
            {
              "id": "1",
              "slug": "game-server",
              "strip_ip": true,
              "github_repo": "cafecito-games/game-server",
              "github_configured": true
            },
            {
              "id": "2",
              "slug": "game-client",
              "strip_ip": false,
              "github_configured": false
            }
          ]
        }
        """#

    static let connectedAppStatusJSON = #"""
        {
          "mode": "app",
          "app_configured": true,
          "connected": true,
          "app_id": 4201,
          "app_slug": "observe-triage",
          "app_name": "Observe",
          "app_html_url": "https://github.com/apps/observe-triage",
          "user_login": "octocat",
          "installation_id": 9001,
          "account_login": "cafecito-games",
          "account_type": "Organization",
          "updated_at": "2026-12-07T12:00:00Z"
        }
        """#

    static let connectJSON = #"""
        {
          "authorize_url": "https://github.com/apps/observe/installations/new?state=abc",
          "state": "abc",
          "mode": "install",
          "expires_at": "2026-12-07T12:15:00Z"
        }
        """#

    static let reposJSON = #"""
        {
          "repositories": [
            {
              "full_name": "cafecito-games/observe",
              "owner": "cafecito-games",
              "name": "observe",
              "private": true,
              "default_branch": "main",
              "html_url": "https://github.com/cafecito-games/observe",
              "installation_id": 9001
            }
          ]
        }
        """#

    static let projectLinkJSON = #"""
        {
          "project_id": "1",
          "repo": "cafecito-games/observe",
          "installation_id": 9001,
          "default_labels": ["bug", "observe"],
          "default_assignees": ["octocat"],
          "updated_at": "2026-12-07T12:00:00Z"
        }
        """#

    static let previewJSON = #"""
        {
          "suggested_title": "Error: TickLoop crash",
          "markdown": "## Summary\nBody text",
          "truncated": true,
          "markdown_length": 4096,
          "max_markdown_length": 65536,
          "sections": [
            {
              "key": "stack_trace",
              "title": "Stack Trace",
              "included": true,
              "truncated": false,
              "item_count": 4
            },
            {
              "key": "logs",
              "title": "Correlated Logs",
              "included": true,
              "truncated": true,
              "item_count": 20
            }
          ],
          "bundle": {
            "generated_at": "2026-12-07T12:00:00Z",
            "project_slug": "game-server",
            "issue": {
              "group_id": "grp_1",
              "project_id": "1",
              "status": "unresolved",
              "level": "error",
              "title": "TickLoop crash",
              "first_seen": "2026-12-07T10:00:00Z",
              "last_seen": "2026-12-07T12:00:00Z",
              "event_count": 5,
              "last_event_id": "evt_5"
            },
            "event_sample_count": 5,
            "hourly_counts_24h": [],
            "affected_servers": [],
            "affected_environments": [],
            "affected_releases": [],
            "recent_events": [],
            "correlated_logs": [],
            "feedback": [],
            "attachments": [],
            "follow_up_commands": [],
            "redactions_applied": 3
          }
        }
        """#

    static let createResultJSON = #"""
        {
          "id": 77,
          "group_id": "grp_1",
          "repo": "cafecito-games/observe",
          "issue_number": 99,
          "html_url": "https://github.com/cafecito-games/observe/issues/99",
          "title": "Error: TickLoop crash",
          "created_by_login": "octocat",
          "created_at": "2026-12-07T12:05:00Z",
          "auth_kind": "user_oauth",
          "truncated": false,
          "markdown_length": 2048,
          "redactions_applied": 1
        }
        """#

    static let badURLCreateResultJSON = #"""
        {
          "id": 77,
          "group_id": "grp_1",
          "repo": "cafecito-games/observe",
          "issue_number": 99,
          "html_url": "javascript:alert(1)",
          "title": "Bad URL",
          "created_at": "2026-12-07T12:05:00Z",
          "auth_kind": "pat",
          "truncated": false,
          "markdown_length": 10,
          "redactions_applied": 0
        }
        """#
}
