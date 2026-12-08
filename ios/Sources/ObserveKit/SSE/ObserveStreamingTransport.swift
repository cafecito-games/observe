// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

/// Internal streaming HTTP transport contract supporting incremental chunked responses (such as SSE).
internal protocol ObserveStreamingTransport: Sendable {
    func openStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, AsyncThrowingStream<Data, any Error>)
}

/// Adapts a generic `ClientTransport` (such as test stubs) to ``ObserveStreamingTransport`` by
/// reading `HTTPBody` byte chunks incrementally without buffering the full stream in memory.
internal struct ClientTransportStreamAdapter: ObserveStreamingTransport, Sendable {
    private let underlying: any ClientTransport

    internal init(underlying: any ClientTransport) {
        self.underlying = underlying
    }

    internal func openStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, AsyncThrowingStream<Data, any Error>) {
        let (response, responseBody) = try await underlying.send(
            request,
            body: nil,
            baseURL: baseURL,
            operationID: operationID
        )
        let stream = AsyncThrowingStream<Data, any Error> { continuation in
            let readerTask = Task {
                guard let responseBody else {
                    continuation.finish()
                    return
                }
                do {
                    for try await chunk in responseBody {
                        if Task.isCancelled {
                            continuation.finish(throwing: ObserveError.cancelled)
                            return
                        }
                        if !chunk.isEmpty {
                            continuation.yield(Data(chunk))
                        }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: ObserveError.classify(error))
                }
            }
            continuation.onTermination = { _ in
                readerTask.cancel()
            }
        }
        return (response, stream)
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

    internal func openStream(
        _ request: HTTPRequest,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, AsyncThrowingStream<Data, any Error>) {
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
        let stream = makeChunkStream(from: asyncBytes, mismatchSnapshot: mismatchSnapshot)
        return (httpResponse, stream)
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

    private func makeChunkStream(
        from asyncBytes: URLSession.AsyncBytes,
        mismatchSnapshot: UInt64
    ) -> AsyncThrowingStream<Data, any Error> {
        let delegateRef = self.delegate
        return AsyncThrowingStream<Data, any Error> { continuation in
            let readerTask = Task {
                await Self.forwardBytes(
                    asyncBytes,
                    delegate: delegateRef,
                    mismatchSnapshot: mismatchSnapshot,
                    to: continuation
                )
            }
            continuation.onTermination = { _ in
                readerTask.cancel()
            }
        }
    }

    private static func forwardBytes(
        _ asyncBytes: URLSession.AsyncBytes,
        delegate: PinnedCertificateDelegate,
        mismatchSnapshot: UInt64,
        to continuation: AsyncThrowingStream<Data, any Error>.Continuation
    ) async {
        var chunkBuffer: [UInt8] = []
        chunkBuffer.reserveCapacity(streamingChunkFlushThreshold)
        do {
            for try await byte in asyncBytes {
                if Task.isCancelled {
                    continuation.finish(throwing: ObserveError.cancelled)
                    return
                }
                chunkBuffer.append(byte)
                if byte == 0x0A || chunkBuffer.count >= streamingChunkFlushThreshold {
                    continuation.yield(Data(chunkBuffer))
                    chunkBuffer.removeAll(keepingCapacity: true)
                }
            }
            if !chunkBuffer.isEmpty {
                continuation.yield(Data(chunkBuffer))
            }
            continuation.finish()
        } catch {
            let pinFailure = isPinningFailureCandidate(error) ? delegate.mismatch(since: mismatchSnapshot) : nil
            if let mismatch = pinFailure {
                continuation.finish(
                    throwing: ObserveError.fingerprintMismatch(
                        expected: mismatch.expected,
                        actual: mismatch.actual
                    )
                )
                return
            }
            continuation.finish(throwing: ObserveError.classify(error))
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
