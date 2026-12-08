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
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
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
                return .notReady(try response.body.json)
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
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                query: Operations.getIssue.Input.Query(limit: limit)
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .notFound(let response):
                throw ObserveError.notFound(message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func patchIssue(
        groupID: String,
        status: Components.Schemas.IssueStatus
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
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .notFound(let response):
                throw ObserveError.notFound(message: try? response.body.json.error)
            case .contentTooLarge(let response):
                throw ObserveError.badRequest(statusCode: 413, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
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
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .notFound(let response):
                throw ObserveError.notFound(message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getAttachment(
        eventID: String,
        name: String
    ) async throws -> Operations.getAttachment.Output.Ok {
        try await perform {
            let output = try await self.generatedClient.getAttachment(
                path: Operations.getAttachment.Input.Path(event_id: eventID, name: name)
            )
            switch output {
            case .ok(let response):
                return response
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .notFound(let response):
                throw ObserveError.notFound(message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func queryFeedback(
        query: Operations.queryFeedback.Input.Query = Operations.queryFeedback.Input.Query()
    ) async throws -> Components.Schemas.FeedbackListResponse {
        try await perform {
            let output = try await self.generatedClient.queryFeedback(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func queryTransactions(
        query: Operations.queryTransactions.Input.Query = Operations.queryTransactions.Input.Query()
    ) async throws -> Components.Schemas.TransactionListResponse {
        try await perform {
            let output = try await self.generatedClient.queryTransactions(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getTrace(traceID: String) async throws -> Components.Schemas.TraceBundle {
        try await perform {
            let output = try await self.generatedClient.getTrace(
                path: Operations.getTrace.Input.Path(trace_id: traceID)
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func querySessions(
        query: Operations.querySessions.Input.Query = Operations.querySessions.Input.Query()
    ) async throws -> Components.Schemas.SessionListResponse {
        try await perform {
            let output = try await self.generatedClient.querySessions(query: query)
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func getAlerts(limit: Int? = nil) async throws -> Components.Schemas.AlertsSnapshot {
        try await perform {
            let output = try await self.generatedClient.getAlerts(
                query: Operations.getAlerts.Input.Query(limit: limit)
            )
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw ObserveError.badRequest(statusCode: 400, message: try? response.body.json.error)
            case .unauthorized(let response):
                throw ObserveError.unauthorized(statusCode: 401, message: try? response.body.json.error)
            case .internalServerError(let response):
                throw ObserveError.serverError(statusCode: 500, message: try? response.body.json.error)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }
}
