// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension ObserveClient {
    internal func getHealthz() async throws -> Components.Schemas.HealthResponse {
        try await perform {
            let output = try await self.generatedClient.getHealthz()
            switch output {
            case .ok(let response):
                return try response.body.json
            case .`default`(let statusCode, let response):
                throw Self.problemError(
                    statusCode: statusCode, problem: try? response.body.application_problem_plus_json)
            }
        }
    }

    internal func getReadyz() async throws -> ReadyzStatus {
        try await perform {
            let output = try await self.generatedClient.getReadyz()
            switch output {
            case .ok(let response):
                return .ready(try response.body.json)
            case .serviceUnavailable(let response):
                return .notReady(try response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getStats() async throws -> Components.Schemas.ServerStats {
        try await perform {
            let output = try await self.generatedClient.getStats()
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

    internal func listProjects() async throws -> Components.Schemas.ProjectListResponse {
        try await perform {
            let output = try await self.generatedClient.listProjects()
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

    internal func listMetricNames(
        query: Operations.listMetricNames.Input.Query = Operations.listMetricNames.Input.Query()
    ) async throws -> Components.Schemas.MetricNameListResponse {
        try await perform {
            let output = try await self.generatedClient.listMetricNames(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func queryMetrics(
        query: Operations.queryMetrics.Input.Query
    ) async throws -> Components.Schemas.MetricQueryResult {
        try await perform {
            let output = try await self.generatedClient.queryMetrics(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func batchQueryMetrics(
        body: Components.Schemas.BatchMetricsRequest
    ) async throws -> Components.Schemas.BatchMetricsResult {
        try await perform {
            let output = try await self.generatedClient.batchQueryMetrics(body: .json(body))
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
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

    internal func getMetricDistribution(
        query: Operations.getMetricDistribution.Input.Query
    ) async throws -> Components.Schemas.MetricDistributionResult {
        try await perform {
            let output = try await self.generatedClient.getMetricDistribution(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func queryLogs(
        query: Operations.queryLogs.Input.Query = Operations.queryLogs.Input.Query()
    ) async throws -> Components.Schemas.LogPage {
        try await perform {
            let output = try await self.generatedClient.queryLogs(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func queryLogFacets(
        query: Operations.queryLogFacets.Input.Query = Operations.queryLogFacets.Input.Query()
    ) async throws -> Components.Schemas.LogFacetsResponse {
        try await perform {
            let output = try await self.generatedClient.queryLogFacets(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal nonisolated func logPages(
        query: Operations.queryLogs.Input.Query = Operations.queryLogs.Input.Query()
    ) -> LogPageSequence {
        LogPageSequence(client: self, query: query)
    }

    internal nonisolated func logRecords(
        query: Operations.queryLogs.Input.Query = Operations.queryLogs.Input.Query()
    ) -> LogRecordSequence {
        LogRecordSequence(client: self, query: query)
    }

    internal func listIssues(
        query: Operations.listIssues.Input.Query = Operations.listIssues.Input.Query()
    ) async throws -> Components.Schemas.IssueListResponse {
        try await perform {
            let output = try await self.generatedClient.listIssues(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getIssue(
        groupID: String,
        limit: Int? = nil
    ) async throws -> Components.Schemas.IssueDetail {
        try await perform {
            let output = try await self.generatedClient.getIssue(
                path: Operations.getIssue.Input.Path(group_id: groupID),
                query: Operations.getIssue.Input.Query(limit: limit.map(Int64.init))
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

    internal func patchIssue(
        groupID: String,
        status: Components.Schemas.UpdateIssueStatusRequest.statusPayload
    ) async throws -> Components.Schemas.IssueGroup {
        try await perform {
            let output = try await self.generatedClient.patchIssue(
                path: Operations.patchIssue.Input.Path(group_id: groupID),
                body: .json(Components.Schemas.UpdateIssueStatusRequest(status: status))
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
            case .contentTooLarge(let response):
                throw Self.problemError(statusCode: 413, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getEvent(eventID: String) async throws -> Components.Schemas.EventRecord {
        try await perform {
            let output = try await self.generatedClient.getEvent(
                path: Operations.getEvent.Input.Path(event_id: eventID)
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

    internal func getAttachment(
        eventID: String,
        name: String
    ) async throws -> Operations.getEventAttachment.Output.Ok {
        try await perform {
            let output = try await self.generatedClient.getEventAttachment(
                path: Operations.getEventAttachment.Input.Path(event_id: eventID, name: name)
            )
            switch output {
            case .ok(let response):
                return response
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

    internal static func problemError(
        statusCode: Int,
        problem: Components.Schemas.ErrorModel?
    ) -> ObserveError {
        ObserveError.fromHTTPStatus(statusCode, message: problem?.detail ?? problem?.title)
    }
}
