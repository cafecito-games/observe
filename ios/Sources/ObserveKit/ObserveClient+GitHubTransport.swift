// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension ObserveClient {
    internal func getGitHubStatusWire() async throws -> Components.Schemas.GitHubStatus {
        try await perform {
            let output = try await self.generatedClient.getGitHubStatus()
            switch output {
            case .ok(let response):
                return try response.body.json
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func postGitHubConnectWire(
        body: Components.Schemas.GitHubConnectRequest
    ) async throws -> Components.Schemas.GitHubConnectResponse {
        try await perform {
            let output = try await self.generatedClient.connectGitHub(body: .json(body))
            switch output {
            case .created(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .conflict(let response):
                throw Self.problemError(statusCode: 409, problem: try? response.body.application_problem_plus_json)
            case .contentTooLarge(let response):
                throw Self.problemError(statusCode: 413, problem: try? response.body.application_problem_plus_json)
            case .unsupportedMediaType(let response):
                throw Self.problemError(statusCode: 415, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func deleteGitHubConnectionWire() async throws -> Components.Schemas.GitHubDisconnectResponse {
        try await perform {
            let output = try await self.generatedClient.disconnectGitHub()
            switch output {
            case .ok(let response):
                return try response.body.json
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func listGitHubRepositoriesWire() async throws -> Components.Schemas.GithubRepositoryListResponse {
        try await perform {
            let output = try await self.generatedClient.listGitHubRepositories()
            switch output {
            case .ok(let response):
                return try response.body.json
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .conflict(let response):
                throw Self.problemError(statusCode: 409, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .badGateway(let response):
                throw Self.problemError(statusCode: 502, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getProjectGitHubLinkWire(project: String) async throws -> Components.Schemas.ProjectGitHubLink {
        try await perform {
            let output = try await self.generatedClient.getProjectGitHubLink(
                path: Operations.getProjectGitHubLink.Input.Path(project: project)
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .notFound(let response):
                throw Self.problemError(statusCode: 404, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func putProjectGitHubLinkWire(
        project: String,
        body: Components.Schemas.ProjectGitHubLinkRequest
    ) async throws -> Components.Schemas.ProjectGitHubLink {
        try await perform {
            let output = try await self.generatedClient.putProjectGitHubLink(
                path: Operations.putProjectGitHubLink.Input.Path(project: project),
                body: .json(body)
            )
            if case .ok(let response) = output {
                return try response.body.json
            }
            throw Self.mapPutProjectGitHubLinkError(output)
        }
    }

    private static func mapPutProjectGitHubLinkError(
        _ output: Operations.putProjectGitHubLink.Output
    ) -> ObserveError {
        switch output {
        case .ok:
            return .transport(message: "Unexpected ok response.")
        case .badRequest(let response):
            return problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
        case .unauthorized(let response):
            return problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
        case .forbidden(let response):
            return problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
        case .notFound(let response):
            return problemError(statusCode: 404, problem: try? response.body.application_problem_plus_json)
        case .conflict(let response):
            return problemError(statusCode: 409, problem: try? response.body.application_problem_plus_json)
        default:
            return mapPutProjectGitHubLinkSecondaryError(output)
        }
    }

    private static func mapPutProjectGitHubLinkSecondaryError(
        _ output: Operations.putProjectGitHubLink.Output
    ) -> ObserveError {
        switch output {
        case .contentTooLarge(let response):
            return problemError(statusCode: 413, problem: try? response.body.application_problem_plus_json)
        case .unsupportedMediaType(let response):
            return problemError(statusCode: 415, problem: try? response.body.application_problem_plus_json)
        case .unprocessableContent(let response):
            return problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
        case .internalServerError(let response):
            return problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
        case .badGateway(let response):
            return problemError(statusCode: 502, problem: try? response.body.application_problem_plus_json)
        case .undocumented(let statusCode, _):
            return ObserveError.fromHTTPStatus(statusCode)
        default:
            return .transport(message: "Unexpected GitHub project link error.")
        }
    }

    internal func deleteProjectGitHubLinkWire(
        project: String
    ) async throws -> Components.Schemas.ProjectGitHubLinkDeleteResponse {
        try await perform {
            let output = try await self.generatedClient.deleteProjectGitHubLink(
                path: Operations.deleteProjectGitHubLink.Input.Path(project: project)
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .notFound(let response):
                throw Self.problemError(statusCode: 404, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getIssueDiagnosticBundleWire(
        groupID: String,
        query: Operations.getIssueDiagnosticBundle.Input.Query
    ) async throws -> Components.Schemas.IssueDiagnosticBundle {
        try await perform {
            let output = try await self.generatedClient.getIssueDiagnosticBundle(
                path: Operations.getIssueDiagnosticBundle.Input.Path(group_id: groupID),
                query: query
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .notFound(let response):
                throw Self.problemError(statusCode: 404, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func createIssueGitHubIssueWire(
        groupID: String,
        body: Components.Schemas.CreateIssueGitHubIssueRequest
    ) async throws -> Components.Schemas.CreateIssueGitHubIssueResponse {
        try await perform {
            let output = try await self.generatedClient.createIssueGitHubIssue(
                path: Operations.createIssueGitHubIssue.Input.Path(group_id: groupID),
                body: .json(body)
            )
            if case .created(let response) = output {
                return try response.body.json
            }
            throw Self.mapCreateGitHubIssueError(output)
        }
    }

    private static func mapCreateGitHubIssueError(
        _ output: Operations.createIssueGitHubIssue.Output
    ) -> ObserveError {
        switch output {
        case .badRequest(let response):
            return problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
        case .unauthorized(let response):
            return problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
        case .forbidden(let response):
            return problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
        case .notFound(let response):
            return problemError(statusCode: 404, problem: try? response.body.application_problem_plus_json)
        case .conflict(let response):
            return problemError(statusCode: 409, problem: try? response.body.application_problem_plus_json)
        case .tooManyRequests(let response):
            return problemError(statusCode: 429, problem: try? response.body.application_problem_plus_json)
        default:
            return mapCreateGitHubIssueSecondaryError(output)
        }
    }

    private static func mapCreateGitHubIssueSecondaryError(
        _ output: Operations.createIssueGitHubIssue.Output
    ) -> ObserveError {
        switch output {
        case .contentTooLarge(let response):
            return problemError(statusCode: 413, problem: try? response.body.application_problem_plus_json)
        case .unsupportedMediaType(let response):
            return problemError(statusCode: 415, problem: try? response.body.application_problem_plus_json)
        case .unprocessableContent(let response):
            return problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
        case .internalServerError(let response):
            return problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
        case .badGateway(let response):
            return problemError(statusCode: 502, problem: try? response.body.application_problem_plus_json)
        case .undocumented(let statusCode, _):
            return ObserveError.fromHTTPStatus(statusCode)
        default:
            return .transport(message: "Unexpected GitHub issue filing error.")
        }
    }
}
