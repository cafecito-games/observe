// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

extension ObserveClient {
    /// Maximum request payload size accepted by default when submitting a dashboard (1 MiB,
    /// matching the server's `PUT /v1/dashboards/{name}` body limit).
    public static let defaultMaxDashboardRequestBytes = 1 << 20
    /// Maximum response payload size accepted by default when decoding a dashboard write response (8 MiB).
    public static let defaultMaxDashboardResponseBytes = DashboardDecoder.defaultMaxResponseBytes

    private struct DashboardSubmissionSpec {
        let name: String
        let revision: Int64?
        let document: Data
        let isDryRun: Bool
        let maxRequestBytes: Int
        let maxResponseBytes: Int
    }

    /// Previews server migration, validation, and structural diff without persisting changes
    /// (`PUT /v1/dashboards/{name}?dry_run=true`).
    public func dryRunDashboard(
        name: String,
        revision: Int64?,
        document: Data,
        maxRequestBytes: Int = ObserveClient.defaultMaxDashboardRequestBytes,
        maxResponseBytes: Int = ObserveClient.defaultMaxDashboardResponseBytes
    ) async throws -> DashboardSubmissionOutcome {
        try await submitDashboard(
            DashboardSubmissionSpec(
                name: name,
                revision: revision,
                document: document,
                isDryRun: true,
                maxRequestBytes: maxRequestBytes,
                maxResponseBytes: maxResponseBytes
            )
        )
    }

    /// Previews a dashboard submission using an explicit create or revision-guarded update intent.
    public func dryRunDashboard(
        name: String,
        intent: DashboardSubmissionIntent,
        document: Data,
        maxRequestBytes: Int = ObserveClient.defaultMaxDashboardRequestBytes,
        maxResponseBytes: Int = ObserveClient.defaultMaxDashboardResponseBytes
    ) async throws -> DashboardSubmissionOutcome {
        let revision = try Self.resolveSubmissionRevision(for: intent)
        return try await dryRunDashboard(
            name: name,
            revision: revision,
            document: document,
            maxRequestBytes: maxRequestBytes,
            maxResponseBytes: maxResponseBytes
        )
    }

    /// Publishes a new or updated dashboard document (`PUT /v1/dashboards/{name}`).
    public func publishDashboard(
        name: String,
        revision: Int64?,
        document: Data,
        maxRequestBytes: Int = ObserveClient.defaultMaxDashboardRequestBytes,
        maxResponseBytes: Int = ObserveClient.defaultMaxDashboardResponseBytes
    ) async throws -> DashboardSubmissionOutcome {
        try await submitDashboard(
            DashboardSubmissionSpec(
                name: name,
                revision: revision,
                document: document,
                isDryRun: false,
                maxRequestBytes: maxRequestBytes,
                maxResponseBytes: maxResponseBytes
            )
        )
    }

    /// Publishes a dashboard using an explicit create or revision-guarded update intent.
    public func publishDashboard(
        name: String,
        intent: DashboardSubmissionIntent,
        document: Data,
        maxRequestBytes: Int = ObserveClient.defaultMaxDashboardRequestBytes,
        maxResponseBytes: Int = ObserveClient.defaultMaxDashboardResponseBytes
    ) async throws -> DashboardSubmissionOutcome {
        let revision = try Self.resolveSubmissionRevision(for: intent)
        return try await publishDashboard(
            name: name,
            revision: revision,
            document: document,
            maxRequestBytes: maxRequestBytes,
            maxResponseBytes: maxResponseBytes
        )
    }

    /// Deletes a stored dashboard on the server (`DELETE /v1/dashboards/{name}`).
    public func deleteDashboard(
        name: String,
        maxResponseBytes: Int = ObserveClient.defaultMaxDashboardResponseBytes
    ) async throws -> DashboardDeleteConfirmation {
        try Self.validateDashboardWriteName(name)
        guard maxResponseBytes > 0 else {
            throw ObserveError.decodingFailed(message: "Dashboard max response size must be positive.")
        }

        let encodedName = try Self.encodeDashboardPathSegment(name)
        var request = HTTPRequest(
            method: .delete,
            scheme: nil,
            authority: nil,
            path: "/v1/dashboards/\(encodedName)"
        )
        request.headerFields[.accept] = "application/json"

        let (response, responseBody) = try await sendMutatingDashboardRequest(
            request: request,
            body: nil,
            operationID: Operations.deleteDashboard.id,
            isDryRun: false
        )
        guard response.status.code == 200 else {
            throw ObserveError.decodingFailed(
                message: "Unexpected HTTP status \(response.status.code) for dashboard deletion."
            )
        }
        let rawData = try await collectDashboardWriteBody(
            responseBody,
            maxBytes: maxResponseBytes,
            isDryRun: false
        )
        return try DashboardWriteDecoder.decodeDeleteConfirmation(
            from: rawData,
            expectedName: name,
            maxBytes: maxResponseBytes
        )
    }

    private func submitDashboard(_ spec: DashboardSubmissionSpec) async throws -> DashboardSubmissionOutcome {
        guard spec.maxResponseBytes > 0 else {
            throw ObserveError.decodingFailed(message: "Dashboard max response size must be positive.")
        }
        let payload = try Self.encodeDashboardSubmissionEnvelope(
            name: spec.name,
            revision: spec.revision,
            document: spec.document,
            maxRequestBytes: spec.maxRequestBytes
        )
        let encodedName = try Self.encodeDashboardPathSegment(spec.name)
        let suffix = spec.isDryRun ? "?dry_run=true" : ""
        let operationID =
            spec.isDryRun ? ObservePipelineTransport.putDashboardDryRunOperationID : Operations.putDashboard.id

        var request = HTTPRequest(
            method: .put,
            scheme: nil,
            authority: nil,
            path: "/v1/dashboards/\(encodedName)\(suffix)"
        )
        request.headerFields[.contentType] = "application/json"
        request.headerFields[.accept] = "application/json"

        let (response, responseBody) = try await sendMutatingDashboardRequest(
            request: request,
            body: HTTPBody(payload),
            operationID: operationID,
            isDryRun: spec.isDryRun
        )
        return try await handleDashboardSubmissionResponse(
            response: response,
            responseBody: responseBody,
            spec: spec
        )
    }

    private func handleDashboardSubmissionResponse(
        response: HTTPResponse,
        responseBody: HTTPBody?,
        spec: DashboardSubmissionSpec
    ) async throws -> DashboardSubmissionOutcome {
        switch response.status.code {
        case 200:
            let rawData = try await collectDashboardWriteBody(
                responseBody,
                maxBytes: spec.maxResponseBytes,
                isDryRun: spec.isDryRun
            )
            return try DashboardWriteDecoder.decodeSubmissionOutcome(
                from: rawData,
                expectedName: spec.name,
                expectedDryRun: spec.isDryRun,
                maxBytes: spec.maxResponseBytes
            )
        case 409:
            let problemData = try await collectBoundedDashboardProblemBody(
                responseBody,
                maxBytes: min(spec.maxResponseBytes, 1 << 20)
            )
            throw ObserveError.dashboardConflict(DashboardWriteDecoder.decodeConflictMetadata(from: problemData))
        case 422:
            let problemData = try await collectBoundedDashboardProblemBody(
                responseBody,
                maxBytes: min(spec.maxResponseBytes, 1 << 20)
            )
            throw ObserveError.dashboardValidationFailed(
                DashboardWriteDecoder.decodeValidationFailure(from: problemData)
            )
        default:
            throw ObserveError.decodingFailed(
                message: "Unexpected HTTP status \(response.status.code) for dashboard submission."
            )
        }
    }

    private func sendMutatingDashboardRequest(
        request: HTTPRequest,
        body: HTTPBody?,
        operationID: String,
        isDryRun: Bool
    ) async throws -> (HTTPResponse, HTTPBody?) {
        do {
            return try await sendRaw(request: request, body: body, operationID: operationID)
        } catch {
            throw isDryRun ? ObserveError.classify(error) : Self.classifyMutatingWriteError(error)
        }
    }

    private func collectDashboardWriteBody(
        _ responseBody: HTTPBody?,
        maxBytes: Int,
        isDryRun: Bool
    ) async throws -> Data {
        do {
            return try await collectBoundedDashboardResponseBody(responseBody, maxBytes: maxBytes)
        } catch {
            throw isDryRun ? ObserveError.classify(error) : Self.classifyMutatingWriteError(error)
        }
    }

    internal static func resolveSubmissionRevision(for intent: DashboardSubmissionIntent) throws -> Int64? {
        switch intent {
        case .create:
            return nil
        case .update(let baselineRevision):
            guard let baselineRevision, baselineRevision > 0 else {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "Updating an existing dashboard requires a positive baseline revision."
                )
            }
            return baselineRevision
        }
    }

    internal static func validateDashboardWriteName(_ name: String) throws {
        guard DashboardNameValidator.isValid(name) else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "Invalid dashboard name '\(name)' (must match ^[a-z0-9][a-z0-9_-]{0,63}$)."
            )
        }
    }

    private static func encodeDashboardPathSegment(_ name: String) throws -> String {
        let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        guard let encoded = name.addingPercentEncoding(withAllowedCharacters: pathAllowed) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid dashboard name.")
        }
        return encoded
    }

    internal static func encodeDashboardSubmissionEnvelope(
        name: String,
        revision: Int64?,
        document: Data,
        maxRequestBytes: Int
    ) throws -> Data {
        try validateDashboardWriteName(name)
        guard maxRequestBytes > 0 else {
            throw ObserveError.badRequest(statusCode: 400, message: "Dashboard max request size must be positive.")
        }
        if let revision, revision <= 0 {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "Dashboard revision must be a positive integer when updating."
            )
        }

        let trimmedDocument = trimASCIIWhitespace(document)
        try validateRawDocumentIdentity(trimmedDocument, expectedName: name, maxRequestBytes: maxRequestBytes)

        let prefix = revision.map { "{\"revision\":\($0),\"document\":" } ?? "{\"document\":"
        var envelope = Data()
        envelope.reserveCapacity(prefix.utf8.count + trimmedDocument.count + 1)
        envelope.append(contentsOf: prefix.utf8)
        envelope.append(trimmedDocument)
        envelope.append(UInt8(ascii: "}"))

        guard envelope.count <= maxRequestBytes else {
            throw ObserveError.badRequest(
                statusCode: 413,
                message: "Dashboard submission exceeds maximum allowed size of \(maxRequestBytes) bytes."
            )
        }
        return envelope
    }

    private static func validateRawDocumentIdentity(
        _ trimmedDocument: Data,
        expectedName: String,
        maxRequestBytes: Int
    ) throws {
        guard !trimmedDocument.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "Dashboard document is required.")
        }
        guard trimmedDocument.count <= maxRequestBytes else {
            throw ObserveError.badRequest(
                statusCode: 413,
                message: "Dashboard submission exceeds maximum allowed size of \(maxRequestBytes) bytes."
            )
        }

        let decodedValue: JSONValue
        do {
            decodedValue = try JSONDecoder().decode(JSONValue.self, from: trimmedDocument)
        } catch {
            throw ObserveError.badRequest(statusCode: 400, message: "Dashboard document is not valid JSON.")
        }
        do {
            try DashboardCanonicalJSON.validateFiniteNumbers(in: decodedValue, path: "")
        } catch {
            throw ObserveError.badRequest(statusCode: 400, message: "Dashboard document contains a non-finite number.")
        }
        guard case .object(let documentObject) = decodedValue else {
            throw ObserveError.badRequest(statusCode: 400, message: "Dashboard document must be a JSON object.")
        }
        guard case .string(let documentName) = documentObject["dashboard"], documentName == expectedName else {
            throw ObserveError.badRequest(
                statusCode: 400,
                message: "Dashboard identity mismatch: URL name '\(expectedName)' does not match document.dashboard."
            )
        }
    }

    private static func trimASCIIWhitespace(_ data: Data) -> Data {
        let isWhitespace: (UInt8) -> Bool = { byte in
            byte == UInt8(ascii: " ")
                || byte == UInt8(ascii: "\t")
                || byte == UInt8(ascii: "\n")
                || byte == UInt8(ascii: "\r")
        }
        guard let first = data.firstIndex(where: { !isWhitespace($0) }),
            let last = data.lastIndex(where: { !isWhitespace($0) })
        else {
            return Data()
        }
        return data[first...last]
    }

    private static func classifyMutatingWriteError(_ error: any Error) -> ObserveError {
        if Task.isCancelled {
            return .cancelled
        }
        let classified = ObserveError.classify(error)
        switch classified {
        case .unreachable(let message), .transport(let message):
            return .indeterminateWriteOutcome(message: message)
        default:
            return classified
        }
    }

    private func collectBoundedDashboardProblemBody(
        _ responseBody: HTTPBody?,
        maxBytes: Int
    ) async throws -> Data {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }
        guard let responseBody else {
            return Data()
        }
        do {
            return try await collectBoundedDashboardResponseBody(responseBody, maxBytes: maxBytes)
        } catch let error as ObserveError where error == .cancelled {
            throw error
        } catch {
            if Task.isCancelled {
                throw ObserveError.cancelled
            }
            return Data()
        }
    }
}
