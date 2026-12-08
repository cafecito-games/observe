// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

/// Control flow signal returned by a pull-based streaming consumer after processing a byte chunk.
internal enum ObserveStreamReadAction: Sendable {
    case continueReading
    case stop
}

/// Pull-based streaming HTTP transport contract supporting incremental chunked responses (such as
/// SSE) with natural backpressure and no intermediate unbounded byte queue.
internal protocol ObserveStreamingTransport: Sendable {
    func withStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String,
        onResponse: (HTTPResponse) async throws -> ObserveStreamReadAction,
        onChunk: (Data) async throws -> ObserveStreamReadAction
    ) async throws
}

/// Adapts a generic `ClientTransport` (such as test stubs) to ``ObserveStreamingTransport`` by
/// pulling `HTTPBody` chunks incrementally without spawning detached producer tasks or unbounded buffers.
internal struct ClientTransportStreamAdapter: ObserveStreamingTransport, Sendable {
    private let underlying: any ClientTransport

    internal init(underlying: any ClientTransport) {
        self.underlying = underlying
    }

    internal func withStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String,
        onResponse: (HTTPResponse) async throws -> ObserveStreamReadAction,
        onChunk: (Data) async throws -> ObserveStreamReadAction
    ) async throws {
        let (response, responseBody) = try await underlying.send(
            request,
            body: nil,
            baseURL: baseURL,
            operationID: operationID
        )
        guard try await onResponse(response) == .continueReading, let responseBody else {
            return
        }
        for try await chunk in responseBody {
            if Task.isCancelled {
                throw ObserveError.cancelled
            }
            if !chunk.isEmpty {
                let action = try await onChunk(Data(chunk))
                if action == .stop {
                    return
                }
            }
        }
    }
}

extension PinnedURLSessionTransport: ObserveStreamingTransport {
    private static let streamingResourceTimeout: TimeInterval = 7 * 24 * 60 * 60
    private static let minimumStreamingRequestTimeout: TimeInterval = 90
    private static let streamingChunkFlushThreshold = 4_096

    internal static func makeStreamingConfiguration(
        from baseConfiguration: URLSessionConfiguration
    ) -> URLSessionConfiguration {
        let streamingConfig = (baseConfiguration.copy() as? URLSessionConfiguration) ?? makeDefaultConfiguration()
        streamingConfig.timeoutIntervalForRequest = max(
            baseConfiguration.timeoutIntervalForRequest,
            minimumStreamingRequestTimeout
        )
        streamingConfig.timeoutIntervalForResource = streamingResourceTimeout
        return streamingConfig
    }

    internal func withStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String,
        onResponse: (HTTPResponse) async throws -> ObserveStreamReadAction,
        onChunk: (Data) async throws -> ObserveStreamReadAction
    ) async throws {
        if let pinnedFingerprint, baseURL.scheme?.lowercased() != "https" {
            throw ObserveError.fingerprintMismatch(
                expected: pinnedFingerprint.canonicalString,
                actual: nil
            )
        }

        let urlRequest = try Self.makeURLRequest(from: request, baseURL: baseURL)
        let mismatchSnapshot = delegate.mismatchCount
        let (asyncBytes, httpURLResponse) = try await startByteStream(
            for: urlRequest,
            mismatchSnapshot: mismatchSnapshot
        )

        let httpResponse = Self.makeHTTPResponse(from: httpURLResponse)
        guard try await onResponse(httpResponse) == .continueReading else {
            return
        }

        try await readChunks(
            from: asyncBytes,
            mismatchSnapshot: mismatchSnapshot,
            onChunk: onChunk
        )
    }

    private func startByteStream(
        for urlRequest: URLRequest,
        mismatchSnapshot: UInt64
    ) async throws -> (URLSession.AsyncBytes, HTTPURLResponse) {
        let asyncBytes: URLSession.AsyncBytes
        let urlResponse: URLResponse
        do {
            (asyncBytes, urlResponse) = try await streamingSession.bytes(for: urlRequest)
        } catch {
            if let mismatch = matchingPinFailure(for: error, since: mismatchSnapshot) {
                throw ObserveError.fingerprintMismatch(
                    expected: mismatch.expected,
                    actual: mismatch.actual
                )
            }
            throw ObserveError.classify(error)
        }

        guard let httpURLResponse = urlResponse as? HTTPURLResponse else {
            throw ObserveError.transport(message: "Expected HTTP response for streaming request.")
        }
        return (asyncBytes, httpURLResponse)
    }

    private func readChunks(
        from asyncBytes: URLSession.AsyncBytes,
        mismatchSnapshot: UInt64,
        onChunk: (Data) async throws -> ObserveStreamReadAction
    ) async throws {
        var chunkBuffer: [UInt8] = []
        chunkBuffer.reserveCapacity(Self.streamingChunkFlushThreshold)
        do {
            for try await byte in asyncBytes {
                if Task.isCancelled {
                    throw ObserveError.cancelled
                }
                chunkBuffer.append(byte)
                if byte == 0x0A || chunkBuffer.count >= Self.streamingChunkFlushThreshold {
                    let action = try await onChunk(Data(chunkBuffer))
                    chunkBuffer.removeAll(keepingCapacity: true)
                    if action == .stop {
                        return
                    }
                }
            }
            if !chunkBuffer.isEmpty {
                _ = try await onChunk(Data(chunkBuffer))
            }
        } catch {
            if let mismatch = matchingPinFailure(for: error, since: mismatchSnapshot) {
                throw ObserveError.fingerprintMismatch(
                    expected: mismatch.expected,
                    actual: mismatch.actual
                )
            }
            throw ObserveError.classify(error)
        }
    }

    internal static func makeURLRequest(from request: HTTPRequest, baseURL: URL) throws -> URLRequest {
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: true) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid Observe server base URL.")
        }
        let rawPath = request.path ?? "/"
        let pathPart: String
        let queryPart: String?
        if let queryIndex = rawPath.firstIndex(of: "?") {
            pathPart = String(rawPath[..<queryIndex])
            queryPart = String(rawPath[rawPath.index(after: queryIndex)...])
        } else {
            pathPart = rawPath
            queryPart = nil
        }

        var basePath = components.percentEncodedPath
        while basePath.hasSuffix("/") {
            basePath.removeLast()
        }
        let normalizedRelativePath = pathPart.hasPrefix("/") ? pathPart : "/\(pathPart)"
        components.percentEncodedPath = basePath + normalizedRelativePath
        components.percentEncodedQuery = queryPart

        guard let resolvedURL = components.url else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid streaming request URL.")
        }

        var urlRequest = URLRequest(url: resolvedURL)
        urlRequest.httpMethod = request.method.rawValue
        for field in request.headerFields {
            urlRequest.addValue(field.value, forHTTPHeaderField: field.name.rawName)
        }
        return urlRequest
    }

    private static func makeHTTPResponse(from response: HTTPURLResponse) -> HTTPResponse {
        var headers = HTTPFields()
        for (rawKey, rawValue) in response.allHeaderFields {
            guard let nameString = rawKey as? String,
                let valueString = rawValue as? String,
                let fieldName = HTTPField.Name(nameString)
            else {
                continue
            }
            headers.append(HTTPField(name: fieldName, value: valueString))
        }
        return HTTPResponse(
            status: HTTPResponse.Status(code: response.statusCode),
            headerFields: headers
        )
    }
}
