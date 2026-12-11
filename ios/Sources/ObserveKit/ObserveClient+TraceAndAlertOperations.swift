// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension ObserveClient {
    internal func queryFeedback(
        query: Operations.queryFeedback.Input.Query = Operations.queryFeedback.Input.Query()
    ) async throws -> Components.Schemas.FeedbackListResponse {
        try await perform {
            let output = try await self.generatedClient.queryFeedback(query: query)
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

    internal func queryTransactions(
        query: Operations.queryTransactions.Input.Query = Operations.queryTransactions.Input.Query()
    ) async throws -> Components.Schemas.TransactionListResponse {
        try await perform {
            let output = try await self.generatedClient.queryTransactions(query: query)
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

    internal func queryTraces(
        query: Operations.queryTraces.Input.Query = Operations.queryTraces.Input.Query()
    ) async throws -> Components.Schemas.TracePage {
        try await perform {
            let output = try await self.generatedClient.queryTraces(query: query)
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

    internal func queryTraceFacets(
        query: Operations.queryTraceFacets.Input.Query = Operations.queryTraceFacets.Input.Query()
    ) async throws -> Components.Schemas.TraceFacetsResponse {
        try await perform {
            let output = try await self.generatedClient.queryTraceFacets(query: query)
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

    internal func getTrace(traceID: String) async throws -> Components.Schemas.TraceBundle {
        try await perform {
            let output = try await self.generatedClient.getTrace(
                path: Operations.getTrace.Input.Path(trace_id: traceID)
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

    internal func querySessions(
        query: Operations.querySessions.Input.Query = Operations.querySessions.Input.Query()
    ) async throws -> Components.Schemas.SessionListResponse {
        try await perform {
            let output = try await self.generatedClient.querySessions(query: query)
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

    internal func getAlerts(limit: Int? = nil) async throws -> Components.Schemas.AlertsSnapshot {
        try await perform {
            let output = try await self.generatedClient.getAlerts(
                query: Operations.getAlerts.Input.Query(limit: limit.map(Int64.init))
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
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }
}
