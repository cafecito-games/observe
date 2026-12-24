// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

/// Task-local capture channel allowing `ObserveClient.fetchTraces` and `fetchTraceFacets` to
/// inspect the exact wire JSON bytes of a 2xx response without losing subsecond nanosecond cuts
/// through `Foundation.Date`'s `Double` representation.
internal enum TraceCoverageCaptureContext {
    @TaskLocal
    internal static var capturedResponseData: LockedValue<Data?>?
}

/// `ClientTransport` decorator preserving raw 2xx response bytes for `queryTraces` and
/// `queryTraceFacets` when a ``TraceCoverageCaptureContext`` task-local box is installed.
internal struct TraceCoverageCaptureTransport: ClientTransport, Sendable {
    private let underlying: any ClientTransport

    internal init(underlying: any ClientTransport) {
        self.underlying = underlying
    }

    internal func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        let (response, responseBody) = try await underlying.send(
            request,
            body: body,
            baseURL: baseURL,
            operationID: operationID
        )
        guard
            operationID == Operations.queryTraces.id || operationID == Operations.queryTraceFacets.id,
            (200..<300).contains(response.status.code),
            let responseBody,
            let captureBox = TraceCoverageCaptureContext.capturedResponseData
        else {
            return (response, responseBody)
        }

        let data = try await Data(collecting: responseBody, upTo: .max)
        captureBox.withLock { $0 = data }
        return (response, HTTPBody(data))
    }
}
