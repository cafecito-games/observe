// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes

extension ObserveClient {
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
    /// Frames are decoded incrementally across arbitrary byte chunk boundaries via
    /// ``SSEFrameDecoder`` and mapped into ``LogRecord`` domain values. Non-2xx responses,
    /// certificate pinning failures, mid-stream `event: error` frames, malformed JSON payloads,
    /// and transport disconnects terminate the stream with a classified ``ObserveError``.
    /// A clean server EOF flushes any final buffered frame before finishing normally.
    public nonisolated func tailLogs(
        _ query: LogQuery = LogQuery(),
        now: Date = Date()
    ) -> AsyncThrowingStream<LogRecord, any Error> {
        let context = TailStreamRequestContext(
            pathAndQuery: LogTailQueryEncoder.pathAndQuery(for: query, now: now),
            baseURL: self.baseURL,
            tokenStore: self.tokenStore,
            streamingTransport: self.streamingTransport,
            nowProvider: self.nowProvider
        )

        return AsyncThrowingStream { continuation in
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

        let (response, byteStream) = try await context.streamingTransport.openStream(
            request,
            baseURL: context.baseURL,
            operationID: tailLogsOperationID
        )

        guard (200..<300).contains(response.status.code) else {
            let errorMessage = try await collectErrorMessage(from: byteStream)
            let retryAfter =
                response.status.code == 429
                ? RetryAfterParser.parse(response.headerFields[.retryAfter], now: context.nowProvider())
                : nil
            throw ObserveError.fromHTTPStatus(
                response.status.code,
                retryAfter: retryAfter,
                message: errorMessage
            )
        }

        var decoder = SSEFrameDecoder()
        for try await chunk in byteStream {
            if Task.isCancelled {
                throw ObserveError.cancelled
            }
            let events = try decoder.feed(chunk)
            try emitDecodedRecords(from: events, into: continuation)
        }

        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        let trailingEvents = try decoder.finish()
        try emitDecodedRecords(from: trailingEvents, into: continuation)
        continuation.finish()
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

    private static func collectErrorMessage(
        from byteStream: AsyncThrowingStream<Data, any Error>
    ) async throws -> String? {
        var collected = Data()
        do {
            for try await chunk in byteStream {
                if Task.isCancelled {
                    throw ObserveError.cancelled
                }
                let remaining = maxTailErrorResponseBytes - collected.count
                if remaining <= 0 {
                    break
                }
                collected.append(chunk.prefix(remaining))
            }
        } catch {
            if ObserveError.classify(error) == .cancelled || Task.isCancelled {
                throw ObserveError.cancelled
            }
        }
        guard !collected.isEmpty else {
            return nil
        }
        return ObservePipelineTransport.decodeErrorMessage(from: collected)
    }
}
