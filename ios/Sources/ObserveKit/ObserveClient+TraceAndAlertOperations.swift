// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

extension ObserveClient {
    private static let maxTraceResponseBytes = 64 * 1024 * 1024

    /// Fetches a correlated trace bundle containing transactions, logs, and events (`GET /v1/traces/{trace_id}`).
    public nonisolated func fetchTrace(traceID: String) async throws -> TraceBundle {
        let trimmedTraceID = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTraceID.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "trace_id is required")
        }

        let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        guard let encodedTraceID = trimmedTraceID.addingPercentEncoding(withAllowedCharacters: pathAllowed) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid trace_id.")
        }

        var mutableRequest = HTTPRequest(
            method: .get,
            scheme: nil,
            authority: nil,
            path: "/v1/traces/\(encodedTraceID)"
        )
        mutableRequest.headerFields[.accept] = "application/json"
        let request = mutableRequest

        let (response, responseBody) = try await performNonisolated {
            try await self.pipelineTransport.send(
                request,
                body: nil,
                baseURL: self.baseURL,
                operationID: Operations.getTrace.id
            )
        }
        guard response.status == .ok else {
            throw ObserveError.fromHTTPStatus(response.status.code)
        }

        let responseData = try await collectBoundedTraceResponseBody(
            responseBody,
            maxBytes: Self.maxTraceResponseBytes
        )
        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        do {
            return try await traceBundleDecoder(responseData, #isolation)
        } catch {
            throw ObserveError.classify(error)
        }
    }

    private nonisolated func collectBoundedTraceResponseBody(
        _ responseBody: HTTPBody?,
        maxBytes: Int
    ) async throws -> Data {
        guard let responseBody else {
            throw ObserveError.decodingFailed(message: "Empty trace response body.")
        }
        if case .known(let expectedLength) = responseBody.length, expectedLength > Int64(maxBytes) {
            throw ObserveError.decodingFailed(
                message: "Trace response exceeds maximum allowed size of \(maxBytes) bytes."
            )
        }

        return try await performNonisolated {
            var data = Data()
            if case .known(let expectedLength) = responseBody.length, expectedLength > 0 {
                data.reserveCapacity(Int(expectedLength))
            }
            for try await chunk in responseBody {
                if Task.isCancelled {
                    throw ObserveError.cancelled
                }
                if chunk.count > maxBytes - data.count {
                    throw ObserveError.decodingFailed(
                        message: "Trace response exceeds maximum allowed size of \(maxBytes) bytes."
                    )
                }
                data.append(contentsOf: chunk)
            }
            return data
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

    /// Queries aggregated distributed trace summaries (`GET /v1/traces`).
    public func fetchTraces(
        _ query: TraceSummaryQuery = TraceSummaryQuery(),
        now: Date = Date()
    ) async throws -> TracePage {
        let wireQuery = try TraceQueryEncoder.makeQueryTracesInput(query, now: now)
        let captureBox = LockedValue<Data?>(nil)
        let dto = try await TraceCoverageCaptureContext.$capturedResponseData.withValue(captureBox) {
            try await self.queryTraces(query: wireQuery)
        }
        let capturedData = captureBox.withLock { $0 }
        do {
            let rawCoverage = try capturedData.flatMap(DomainMapper.decodeRawTraceCoverage(from:))
            return try DomainMapper.mapTracePage(
                dto,
                rawCoverage: rawCoverage,
                allowPartial: query.allowPartial
            )
        } catch {
            throw ObserveError.classify(error)
        }
    }

    /// Discovers contextual promoted and transaction tag facets (`GET /v1/traces/facets`).
    public func fetchTraceFacets(
        _ query: TraceFacetQuery = TraceFacetQuery(),
        now: Date = Date()
    ) async throws -> TraceFacetsResult {
        let wireQuery = try TraceQueryEncoder.makeQueryTraceFacetsInput(query, now: now)
        let captureBox = LockedValue<Data?>(nil)
        let dto = try await TraceCoverageCaptureContext.$capturedResponseData.withValue(captureBox) {
            try await self.queryTraceFacets(query: wireQuery)
        }
        let capturedData = captureBox.withLock { $0 }
        do {
            let rawEnvelope = try capturedData.map(DomainMapper.decodeRawTraceFacetsCoverage(from:))
            return try DomainMapper.mapTraceFacets(
                dto,
                rawEnvelope: rawEnvelope,
                allowPartial: query.allowPartial
            )
        } catch {
            throw ObserveError.classify(error)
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

    internal func queryServiceGraph(
        query: Operations.queryServiceGraph.Input.Query
    ) async throws -> Components.Schemas.ServiceGraph {
        try await perform {
            let output = try await self.generatedClient.queryServiceGraph(query: query)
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
