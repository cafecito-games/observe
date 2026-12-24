// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient GitHub & Diagnostic Bundle Operations")
struct ObserveClientGitHubOperationsTests {
    @Test("Calls GitHub status, connect, repositories, project link, and disconnect endpoints")
    func callsGitHubIntegrationEndpoints() async throws {
        let transport = Self.makeIntegrationTransport()
        let service = LiveGitHubIntegrationService(client: Self.makeClient(transport: transport))

        let status = try await service.fetchGitHubStatus()
        #expect(status.connected)
        #expect(status.userLogin == "octocat")

        let session = try await service.startGitHubConnect(returnURI: "observe://github/callback", mode: .install)
        #expect(session.state == "s1")

        let repositories = try await service.listGitHubRepositories()
        #expect(repositories.map(\.fullName) == ["cafecito-games/observe"])

        let updatedLink = try await service.updateProjectGitHubLink(
            project: "1",
            update: ObserveProjectGitHubLinkUpdate(repo: "cafecito-games/observe", defaultLabels: ["bug"])
        )
        #expect(updatedLink.repo == "cafecito-games/observe")

        let fetchedLink = try await service.fetchProjectGitHubLink(project: "1")
        #expect(fetchedLink.defaultLabels == ["bug"])

        #expect(try await service.deleteProjectGitHubLink(project: "1"))
        #expect(try await service.disconnectGitHub())
    }

    @Test("Fetches diagnostic bundle preview, files GitHub issue, and invalidates caches on 201 and 409")
    func filesGitHubIssueAndInvalidatesCache() async throws {
        let counter = RequestCounter()
        let transport = Self.makeFilingTransport(counter: counter)
        let client = Self.makeClient(transport: transport)
        let issueService = LiveIssueService(client: client, issueListTTL: 60, issueDetailTTL: 60, eventTTL: 60)

        _ = try await issueService.fetchIssueDetail(groupID: "grp_1")
        _ = try await issueService.fetchIssueDetail(groupID: "grp_1")
        #expect(counter.detailCalls == 1)

        let preview = try await issueService.fetchDiagnosticBundle(groupID: "grp_1", additionalNotes: "check deploy")
        #expect(preview.suggestedTitle == "Error: Crash")

        let filed = try await issueService.createGitHubIssue(
            groupID: "grp_1",
            request: ObserveCreateGitHubIssueRequest(title: "Custom Title", labels: ["bug"])
        )
        #expect(filed.link.issueNumber == 42)

        _ = try await issueService.fetchIssueDetail(groupID: "grp_1")
        #expect(counter.detailCalls == 2)

        do {
            _ = try await issueService.createGitHubIssue(
                groupID: "grp_1",
                request: ObserveCreateGitHubIssueRequest()
            )
            Issue.record("Expected 409 Conflict")
        } catch let error as ObserveError {
            #expect(error.isConflict)
        }

        _ = try await issueService.fetchIssueDetail(groupID: "grp_1")
        #expect(counter.detailCalls == 3)
    }

    @Test("Never automatically retries createGitHubIssue on 5xx or transport errors even with default retry policy")
    func doesNotRetryCreateGitHubIssueOnTransientFailures() async {
        let serverErrorTransport = StubClientTransport { _, _, _ in
            var headers = HTTPFields()
            headers[.contentType] = "application/problem+json"
            let response = HTTPResponse(status: HTTPResponse.Status(code: 500), headerFields: headers)
            let body = HTTPBody(Data(#"{"title":"Internal Server Error","detail":"persisting link failed"}"#.utf8))
            return (response, body)
        }
        let serverErrorClient = Self.makeRetryingClient(transport: serverErrorTransport)
        await #expect(throws: ObserveError.self) {
            _ = try await serverErrorClient.createGitHubIssue(groupID: "grp_1")
        }
        #expect(serverErrorTransport.attemptCount == 1)

        let timeoutTransport = StubClientTransport { _, _, _ in
            throw URLError(.timedOut)
        }
        let timeoutClient = Self.makeRetryingClient(transport: timeoutTransport)
        await #expect(throws: ObserveError.self) {
            _ = try await timeoutClient.createGitHubIssue(groupID: "grp_1")
        }
        #expect(timeoutTransport.attemptCount == 1)
    }

    private static func makeRetryingClient(transport: any ClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: URL(string: "https://observe.example.com:8081")!,
            bearerToken: "obs_dev_test",
            retryPolicy: ObserveRetryPolicy(maxRetries: 3, baseDelay: 0, maxDelay: 0),
            transport: transport,
            sleep: { _ in }
        )
    }

    private static func makeIntegrationTransport() -> StubClientTransport {
        StubClientTransport { request, _, operationID in
            switch operationID {
            case Operations.getGitHubStatus.id:
                return jsonResponse(status: 200, json: GitHubClientPayloads.statusJSON)
            case Operations.connectGitHub.id:
                return jsonResponse(status: 201, json: GitHubClientPayloads.connectJSON)
            case Operations.listGitHubRepositories.id:
                return jsonResponse(status: 200, json: GitHubClientPayloads.repositoriesJSON)
            case Operations.putProjectGitHubLink.id,
                Operations.getProjectGitHubLink.id:
                return jsonResponse(status: 200, json: GitHubClientPayloads.projectLinkJSON)
            case Operations.deleteProjectGitHubLink.id:
                return jsonResponse(status: 200, json: #"{"project_id":"1","unlinked":true}"#)
            case Operations.disconnectGitHub.id:
                return jsonResponse(status: 200, json: #"{"disconnected":true}"#)
            default:
                Issue.record("Unexpected operation \(operationID) for path \(request.path ?? "")")
                return jsonResponse(status: 500, json: #"{"title":"Unexpected"}"#)
            }
        }
    }

    private static func makeFilingTransport(counter: RequestCounter) -> StubClientTransport {
        StubClientTransport { request, _, operationID in
            switch operationID {
            case Operations.getIssue.id:
                counter.detailCalls += 1
                return jsonResponse(status: 200, json: GitHubClientPayloads.issueDetailJSON)
            case Operations.getIssueDiagnosticBundle.id:
                let path = request.path ?? ""
                #expect(path.contains("note=check+deploy") || path.contains("note=check%20deploy"))
                return jsonResponse(status: 200, json: GitHubClientPayloads.diagnosticBundleJSON)
            case Operations.createIssueGitHubIssue.id:
                counter.createCalls += 1
                if counter.createCalls == 1 {
                    return jsonResponse(status: 201, json: GitHubClientPayloads.createIssueJSON)
                }
                var headers = HTTPFields()
                headers[.contentType] = "application/problem+json"
                let response = HTTPResponse(status: HTTPResponse.Status(code: 409), headerFields: headers)
                return (
                    response,
                    HTTPBody(Data(#"{"title":"Conflict","detail":"GitHub issue already linked."}"#.utf8))
                )
            default:
                return jsonResponse(status: 500, json: #"{"title":"Unexpected"}"#)
            }
        }
    }

    private static func makeClient(transport: any ClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: URL(string: "https://observe.example.com:8081")!,
            bearerToken: "obs_dev_test",
            retryPolicy: ObserveRetryPolicy(maxRetries: 0, baseDelay: 0, maxDelay: 0),
            transport: transport
        )
    }
}

private final class RequestCounter: @unchecked Sendable {
    var detailCalls = 0
    var createCalls = 0
}

private enum GitHubClientPayloads {
    static let statusJSON = #"{"mode":"app","app_configured":true,"connected":true,"user_login":"octocat"}"#

    static let connectJSON = #"""
        {
          "authorize_url": "https://github.com/apps/observe/installations/new?state=s1",
          "state": "s1",
          "mode": "install",
          "expires_at": "2026-12-07T12:15:00Z"
        }
        """#

    static let repositoriesJSON = #"""
        {
          "repositories": [
            {
              "full_name": "cafecito-games/observe",
              "owner": "cafecito-games",
              "name": "observe",
              "private": true
            }
          ]
        }
        """#

    static let projectLinkJSON = #"""
        {
          "project_id": "1",
          "repo": "cafecito-games/observe",
          "default_labels": ["bug"],
          "default_assignees": [],
          "updated_at": "2026-12-07T12:00:00Z"
        }
        """#

    static let issueDetailJSON = #"""
        {
          "issue": {
            "group_id": "grp_1",
            "project_id": "1",
            "status": "unresolved",
            "level": "error",
            "title": "Crash",
            "first_seen": "2026-12-07T10:00:00Z",
            "last_seen": "2026-12-07T12:00:00Z",
            "event_count": 2,
            "last_event_id": "evt_2"
          },
          "events": []
        }
        """#

    static let diagnosticBundleJSON = #"""
        {
          "suggested_title": "Error: Crash",
          "markdown": "## Summary",
          "truncated": false,
          "markdown_length": 10,
          "max_markdown_length": 65536,
          "sections": [
            {
              "key": "stack_trace",
              "title": "Stack Trace",
              "included": true,
              "truncated": false,
              "item_count": 2
            }
          ],
          "bundle": {
            "generated_at": "2026-12-07T12:00:00Z",
            "issue": {
              "group_id": "grp_1",
              "project_id": "1",
              "status": "unresolved",
              "level": "error",
              "title": "Crash",
              "first_seen": "2026-12-07T10:00:00Z",
              "last_seen": "2026-12-07T12:00:00Z",
              "event_count": 2,
              "last_event_id": "evt_2"
            },
            "event_sample_count": 2,
            "hourly_counts_24h": [],
            "affected_servers": [],
            "affected_environments": [],
            "affected_releases": [],
            "recent_events": [],
            "correlated_logs": [],
            "feedback": [],
            "attachments": [],
            "follow_up_commands": [],
            "redactions_applied": 0
          }
        }
        """#

    static let createIssueJSON = #"""
        {
          "id": 9,
          "group_id": "grp_1",
          "repo": "cafecito-games/observe",
          "issue_number": 42,
          "html_url": "https://github.com/cafecito-games/observe/issues/42",
          "title": "Custom Title",
          "created_at": "2026-12-07T12:05:00Z",
          "auth_kind": "user_oauth",
          "truncated": false,
          "markdown_length": 100,
          "redactions_applied": 0
        }
        """#
}
