// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

@testable import ObserveKit

internal enum ObserveTestFixtures {
    internal static let baseURL = URL(string: "https://observe.example.com")!
}

internal final class SleepRecorder: Sendable {
    private let storage = LockedValue<[Duration]>([])

    internal func record(_ duration: Duration) {
        storage.withLock { $0.append(duration) }
    }

    internal var recorded: [Duration] {
        storage.withLock { $0 }
    }
}

internal actor AsyncSignal {
    private var signaled = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    internal func signal() {
        signaled = true
        let pending = waiters
        waiters.removeAll()
        for waiter in pending {
            waiter.resume()
        }
    }

    internal func wait() async {
        if signaled {
            return
        }
        await withCheckedContinuation { continuation in
            waiters.append(continuation)
        }
    }
}

internal struct RecordedTransportRequest: Sendable {
    internal let request: HTTPRequest
    internal let bodyData: Data?
    internal let baseURL: URL
    internal let operationID: String
}

internal final class StubClientTransport: ClientTransport, Sendable {
    internal typealias Handler = @Sendable (HTTPRequest, Data?, String) async throws -> (HTTPResponse, HTTPBody?)

    private let handler: Handler
    private let state = LockedValue<[RecordedTransportRequest]>([])

    internal init(handler: @escaping Handler) {
        self.handler = handler
    }

    internal var recordedRequests: [RecordedTransportRequest] {
        state.withLock { $0 }
    }

    internal var attemptCount: Int {
        state.withLock { $0.count }
    }

    internal func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        let bodyData: Data?
        if let body {
            bodyData = try await Data(collecting: body, upTo: 1 << 20)
        } else {
            bodyData = nil
        }
        state.withLock { records in
            records.append(
                RecordedTransportRequest(
                    request: request,
                    bodyData: bodyData,
                    baseURL: baseURL,
                    operationID: operationID
                )
            )
        }
        return try await handler(request, bodyData, operationID)
    }
}

internal func jsonResponse(
    status: Int,
    json: String,
    headers: HTTPFields = HTTPFields()
) -> (HTTPResponse, HTTPBody?) {
    var responseHeaders = headers
    responseHeaders[.contentType] = "application/json"
    let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: responseHeaders)
    return (response, HTTPBody(Data(json.utf8)))
}
