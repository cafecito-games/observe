// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes

extension ObserveClient {
    /// Default maximum number of decoded ``LogRecord`` items buffered in the SSE tail stream
    /// before oldest unread records are evicted under backpressure.
    public static let defaultTailBufferLimit = 1_000

    private static let tailLogsOperationID = "tailLogs"
    private static let maxTailErrorResponseBytes = 64 * 1024

    private struct TailStreamRequestContext: Sendable {
        let pathAndQuery: String
        let baseURL: URL
        let tokenStore: BearerTokenStore
        let streamingTransport: any ObserveStreamingTransport
        let nowProvider: NowFunction
    }

    /// Opens a live Server-Sent Events stream from `GET /v1/logs/tail` using this client's
    /// bearer token and certificate-pinned `URLSession`.
    ///
    /// Frames are pulled incrementally across arbitrary byte chunk boundaries via
    /// ``SSEFrameDecoder`` and mapped into ``LogRecord`` domain values inside a bounded
    /// `.bufferingNewest(bufferLimit)` stream so bursts cannot grow memory unboundedly.
    /// Non-2xx responses, certificate pinning failures, mid-stream `event: error` frames,
    /// malformed JSON payloads, and transport disconnects terminate the stream with a classified
    /// ``ObserveError``. A clean server EOF flushes any final buffered frame before finishing.
    public nonisolated func tailLogs(
        _ query: LogQuery = LogQuery(),
        now: Date = Date(),
        bufferLimit: Int = ObserveClient.defaultTailBufferLimit
    ) -> AsyncThrowingStream<LogRecord, any Error> {
        let resolvedBufferLimit = max(1, bufferLimit)
        let pathResult = Result {
            try LogTailQueryEncoder.validatedPathAndQuery(for: query, now: now)
        }

        return AsyncThrowingStream(bufferingPolicy: .bufferingNewest(resolvedBufferLimit)) { continuation in
            let pathAndQuery: String
            switch pathResult {
            case .success(let validatedPath):
                pathAndQuery = validatedPath
            case .failure(let error):
                continuation.finish(throwing: ObserveError.classify(error))
                return
            }

            let context = TailStreamRequestContext(
                pathAndQuery: pathAndQuery,
                baseURL: self.baseURL,
                tokenStore: self.tokenStore,
                streamingTransport: self.streamingTransport,
                nowProvider: self.nowProvider
            )
            let streamTask = Task {
                do {
                    try await Self.runLogTailStream(context: context, continuation: continuation)
                } catch {
                    continuation.finish(throwing: ObserveError.classify(error))
                }
            }
            continuation.onTermination = { _ in
                streamTask.cancel()
            }
        }
    }

    private static func runLogTailStream(
        context: TailStreamRequestContext,
        continuation: AsyncThrowingStream<LogRecord, any Error>.Continuation
    ) async throws {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        let request = makeTailRequest(context: context)
        var httpResponse: HTTPResponse?
        var errorBody = Data()
        var decoder = SSEFrameDecoder()

        do {
            try await context.streamingTransport.withStream(
                request,
                baseURL: context.baseURL,
                operationID: tailLogsOperationID,
                onResponse: { response in
                    httpResponse = response
                    return .continueReading
                },
                onChunk: { chunk in
                    if Task.isCancelled {
                        throw ObserveError.cancelled
                    }
                    guard let statusCode = httpResponse?.status.code, (200..<300).contains(statusCode) else {
                        return appendErrorChunk(chunk, to: &errorBody)
                    }
                    let events = try decoder.feed(chunk)
                    try emitDecodedRecords(from: events, into: continuation)
                    return .continueReading
                }
            )
        } catch {
            throw classifyTailStreamError(
                error,
                httpResponse: httpResponse,
                errorBody: errorBody,
                now: context.nowProvider()
            )
        }

        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        if let response = httpResponse, !(200..<300).contains(response.status.code) {
            throw makeHTTPFailureError(
                response: response,
                errorBody: errorBody,
                now: context.nowProvider()
            )
        }

        let trailingEvents = try decoder.finish()
        try emitDecodedRecords(from: trailingEvents, into: continuation)
        continuation.finish()
    }

    private static func makeTailRequest(context: TailStreamRequestContext) -> HTTPRequest {
        var request = HTTPRequest(
            method: .get,
            scheme: nil,
            authority: nil,
            path: context.pathAndQuery
        )
        request.headerFields[.accept] = "text/event-stream"
        request.headerFields[.cacheControl] = "no-cache"
        if let token = context.tokenStore.currentToken {
            request.headerFields[.authorization] = "Bearer \(token)"
        }
        return request
    }

    private static func appendErrorChunk(_ chunk: Data, to errorBody: inout Data) -> ObserveStreamReadAction {
        let remaining = maxTailErrorResponseBytes - errorBody.count
        guard remaining > 0 else {
            return .stop
        }
        errorBody.append(chunk.prefix(remaining))
        return errorBody.count >= maxTailErrorResponseBytes ? .stop : .continueReading
    }

    private static func classifyTailStreamError(
        _ error: any Error,
        httpResponse: HTTPResponse?,
        errorBody: Data,
        now: Date
    ) -> any Error {
        if ObserveError.classify(error) == .cancelled || Task.isCancelled {
            return ObserveError.cancelled
        }
        if let response = httpResponse, !(200..<300).contains(response.status.code) {
            return makeHTTPFailureError(response: response, errorBody: errorBody, now: now)
        }
        return error
    }

    private static func makeHTTPFailureError(
        response: HTTPResponse,
        errorBody: Data,
        now: Date
    ) -> ObserveError {
        let errorMessage = errorBody.isEmpty ? nil : ObservePipelineTransport.decodeErrorMessage(from: errorBody)
        let retryAfter =
            response.status.code == 429
            ? RetryAfterParser.parse(response.headerFields[.retryAfter], now: now)
            : nil
        return ObserveError.fromHTTPStatus(
            response.status.code,
            retryAfter: retryAfter,
            message: errorMessage
        )
    }

    private static func emitDecodedRecords(
        from events: [SSEEvent],
        into continuation: AsyncThrowingStream<LogRecord, any Error>.Continuation
    ) throws {
        for event in events {
            switch try SSELogRecordDecoder.decode(event) {
            case .record(let record):
                continuation.yield(record)
            case .ignored:
                continue
            }
        }
    }
}
