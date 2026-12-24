// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Outcome of interpreting a single ``SSEEvent`` from `GET /v1/logs/tail`.
public enum LogTailFrameOutcome: Sendable, Hashable {
    /// A structured log record ready to yield to subscribers.
    case record(LogRecord)
    /// A non-record control or heartbeat event that should be ignored.
    case ignored
}

/// Converts decoded ``SSEEvent`` frames into ``LogRecord`` domain values or typed ``ObserveError`` failures.
public enum SSELogRecordDecoder: Sendable {
    private struct MidStreamErrorPayload: Decodable {
        let status: Int?
        let code: Int?
        let error: String?
        let detail: String?
        let title: String?
        let message: String?
    }

    /// Decodes a single SSE event from `/v1/logs/tail`.
    ///
    /// - Throws: ``ObserveError`` when the server sends a mid-stream `event: error` frame or
    ///   when a log payload cannot be decoded or mapped.
    public static func decode(_ event: SSEEvent) throws -> LogTailFrameOutcome {
        let normalizedEventName = event.event?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()

        if normalizedEventName == "error" {
            throw decodeMidStreamError(from: event.data)
        }

        if let name = normalizedEventName, !Self.isRecordEventName(name) {
            return .ignored
        }

        let payloadData = Data(event.data.utf8)
        let record = try ObserveWireDecoder.decodeLogRecord(from: payloadData)
        return .record(record)
    }

    private static func isRecordEventName(_ normalizedName: String) -> Bool {
        normalizedName.isEmpty || normalizedName == "message" || normalizedName == "log"
    }

    private static func decodeMidStreamError(from rawData: String) -> ObserveError {
        let trimmed = rawData.trimmingCharacters(in: .whitespacesAndNewlines)
        let data = Data(trimmed.utf8)

        if let payload = try? JSONDecoder().decode(MidStreamErrorPayload.self, from: data) {
            let message = firstNonEmpty([payload.error, payload.detail, payload.message, payload.title])
            if let statusCode = payload.status ?? payload.code, statusCode >= 400 {
                return ObserveError.fromHTTPStatus(statusCode, message: message)
            }
            return .serverError(statusCode: 500, message: message ?? "Log stream error.")
        }

        return .serverError(
            statusCode: 500,
            message: trimmed.isEmpty ? "Log stream error." : trimmed
        )
    }

    private static func firstNonEmpty(_ candidates: [String?]) -> String? {
        for candidate in candidates {
            if let trimmed = candidate?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
                return trimmed
            }
        }
        return nil
    }
}
