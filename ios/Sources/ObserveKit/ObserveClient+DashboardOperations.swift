// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

extension ObserveClient {
    /// Lists stored dashboard summaries ordered by name (`GET /v1/dashboards`).
    public func listDashboards() async throws -> [DashboardSummary] {
        let dto = try await listDashboardsWire()
        return try performDashboardMapping { try DomainMapper.mapDashboardSummaries(dto) }
    }

    /// Fetches a full stored dashboard record through the raw authenticated/pinned pipeline
    /// and decodes it losslessly (`GET /v1/dashboards/{name}`).
    public func getDashboard(
        name: String,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) async throws -> DashboardRecord {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "dashboard name is required")
        }
        guard maxBytes > 0 else {
            throw ObserveError.decodingFailed(message: "Dashboard max response size must be positive.")
        }

        let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        guard let encodedName = trimmedName.addingPercentEncoding(withAllowedCharacters: pathAllowed) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid dashboard name.")
        }

        var request = HTTPRequest(
            method: .get,
            scheme: nil,
            authority: nil,
            path: "/v1/dashboards/\(encodedName)"
        )
        request.headerFields[.accept] = "application/json"

        let (_, responseBody) = try await sendRaw(
            request: request,
            body: nil,
            operationID: Operations.getDashboard.id
        )
        let rawData = try await collectBoundedDashboardResponseBody(responseBody, maxBytes: maxBytes)
        return try DashboardDecoder.decodeRecord(
            from: rawData,
            expectedName: trimmedName,
            maxBytes: maxBytes
        )
    }

    internal func listDashboardsWire() async throws -> Components.Schemas.DashboardListResponse {
        try await perform {
            let output = try await self.generatedClient.listDashboards()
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

    internal func collectBoundedDashboardResponseBody(
        _ responseBody: HTTPBody?,
        maxBytes: Int
    ) async throws -> Data {
        guard let responseBody else {
            throw ObserveError.decodingFailed(message: "Dashboard response body is empty.")
        }
        if case .known(let expectedLength) = responseBody.length, expectedLength > Int64(maxBytes) {
            throw ObserveError.decodingFailed(
                message: "Dashboard response exceeds maximum allowed size of \(maxBytes) bytes."
            )
        }

        return try await perform {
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
                        message: "Dashboard response exceeds maximum allowed size of \(maxBytes) bytes."
                    )
                }
                data.append(contentsOf: chunk)
            }
            return data
        }
    }

    private func performDashboardMapping<T>(_ map: () throws -> T) throws -> T {
        do {
            return try map()
        } catch {
            throw ObserveError.classify(error)
        }
    }
}
