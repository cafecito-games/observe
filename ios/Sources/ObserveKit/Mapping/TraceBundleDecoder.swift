// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Direct `JSONSerialization`-backed decoder for `GET /v1/traces/{trace_id}` responses.
///
/// Decodes `TraceBundle` records and their dynamic payload/attribute trees in a single pass
/// without traversing `OpenAPIValueContainer`'s trial-and-error `Codable` loop.
internal enum TraceBundleDecoder: Sendable {
    internal static func decode(from data: Data) throws -> TraceBundle {
        guard !data.isEmpty else {
            throw ObserveError.decodingFailed(message: "Empty trace response body.")
        }

        let parsedObject: Any
        do {
            parsedObject = try JSONSerialization.jsonObject(with: data, options: [])
        } catch {
            throw ObserveError.decodingFailed(
                message: "Malformed trace JSON: \(error.localizedDescription)"
            )
        }

        guard let rootObject = parsedObject as? [String: Any] else {
            throw ObserveError.decodingFailed(message: "Trace response must be a JSON object.")
        }

        do {
            return try decodeBundle(from: rootObject)
        } catch is MappingError {
            return try decodeViaLegacyDTO(from: data)
        } catch {
            throw ObserveError.classify(error)
        }
    }

    private static func decodeViaLegacyDTO(from data: Data) throws -> TraceBundle {
        do {
            let dto = try ObserveWireDecoder.makeJSONDecoder().decode(
                Components.Schemas.TraceBundle.self,
                from: data
            )
            return try DomainMapper.mapTraceBundle(dto)
        } catch {
            throw ObserveError.classify(error)
        }
    }
}

extension TraceBundleDecoder {
    private static func decodeBundle(from root: [String: Any]) throws -> TraceBundle {
        _ = try optionalBool(in: root, key: "logs_truncated", path: "logs_truncated")
        let traceID = try requireNonEmptyString(in: root, key: "trace_id", typeName: "TraceBundle", path: "trace_id")
        let rawTransactions = try requireArray(in: root, key: "transactions", path: "transactions")
        let rawLogs = try requireArray(in: root, key: "logs", path: "logs")
        let rawEvents = try requireArray(in: root, key: "events", path: "events")

        let transactions = try decodeArrayElements(rawTransactions, fieldName: "transactions") { object, index in
            try decodeTransactionRecord(from: object, index: index)
        }
        let logs = try decodeArrayElements(rawLogs, fieldName: "logs") { object, index in
            try decodeLogRecord(from: object, index: index)
        }
        let events = try decodeArrayElements(rawEvents, fieldName: "events") { object, index in
            try decodeEventRecord(from: object, index: index)
        }

        return TraceBundle(traceID: traceID, transactions: transactions, logs: logs, events: events)
    }

    private static func decodeTransactionRecord(
        from object: [String: Any],
        index: Int
    ) throws -> TransactionRecord {
        let typeName = "TransactionRecord"
        func path(_ key: String) -> String { "transactions[\(index)].\(key)" }

        let traceID = try requireNonEmptyString(in: object, key: "trace_id", typeName: typeName, path: path("trace_id"))
        let timestamp = try requireTimestamp(in: object, key: "timestamp", path: path("timestamp"))
        let durationMilliseconds = try DomainMapper.requireNonNegativeFiniteDuration(
            try requireDouble(in: object, key: "duration_ms", path: path("duration_ms"))
        )
        let spanCount = try DomainMapper.requireNonNegativeInt(
            try requireInt64(in: object, key: "span_count", path: path("span_count")),
            typeName: typeName,
            field: "span_count"
        )
        let service = try optionalTrimmedString(in: object, key: "service", path: path("service"))
        let payload = try JSONValue.mapJSONObject(object["payload"], typeName: typeName, field: "payload")
        let startTimestamp = try DomainMapper.resolveTransactionStartTimestamp(
            payload: payload,
            endTimestamp: timestamp,
            durationMilliseconds: durationMilliseconds
        )
        let spans = try DomainMapper.extractSpans(from: payload, defaultTraceID: traceID, defaultService: service)

        return TransactionRecord(
            eventID: try requireNonEmptyString(in: object, key: "event_id", typeName: typeName, path: path("event_id")),
            traceID: traceID,
            spanID: try requireNonEmptyString(in: object, key: "span_id", typeName: typeName, path: path("span_id")),
            parentSpanID: DomainMapper.extractParentSpanID(from: payload),
            startTimestamp: startTimestamp,
            timestamp: timestamp,
            projectID: try requireNonEmptyString(
                in: object, key: "project_id", typeName: typeName, path: path("project_id")),
            name: try requireNonEmptyString(in: object, key: "name", typeName: typeName, path: path("name")),
            operation: try optionalTrimmedString(in: object, key: "op", path: path("op")),
            status: try optionalTrimmedString(in: object, key: "status", path: path("status"))
                .map(SpanStatus.init(wireValue:)),
            durationMilliseconds: durationMilliseconds,
            service: service,
            serverID: try optionalTrimmedString(in: object, key: "server_id", path: path("server_id")),
            environment: try optionalTrimmedString(in: object, key: "environment", path: path("environment")),
            release: try optionalTrimmedString(in: object, key: "release", path: path("release")),
            spanCount: spanCount,
            spans: spans,
            tags: try optionalStringMap(in: object, key: "tags", path: path("tags")),
            payload: payload
        )
    }

    private static func decodeLogRecord(from object: [String: Any], index: Int) throws -> LogRecord {
        let typeName = "LogRecord"
        let recordID = try DomainMapper.optionalPositiveID(
            try optionalInt64(in: object, key: "id", path: "logs[\(index)].id"),
            typeName: typeName,
            field: "id"
        )
        let timestamp = try requireTimestamp(in: object, key: "timestamp", path: "logs[\(index)].timestamp")
        let projectID = try requireNonEmptyString(
            in: object, key: "project_id", typeName: typeName, path: "logs[\(index)].project_id")
        let severity = try DomainMapper.requireNonNegativeInt(
            try requireInt64(in: object, key: "severity", path: "logs[\(index)].severity"),
            typeName: typeName,
            field: "severity"
        )
        let level = try LogLevel.fromWire(
            level: try requireString(in: object, key: "level", path: "logs[\(index)].level"),
            severity: severity,
            typeName: typeName
        )

        return LogRecord(
            recordID: recordID,
            timestamp: timestamp,
            projectID: projectID,
            level: level,
            severity: severity,
            service: try optionalTrimmedString(in: object, key: "service", path: "logs[\(index)].service"),
            serverID: try optionalTrimmedString(in: object, key: "server_id", path: "logs[\(index)].server_id"),
            environment: try optionalTrimmedString(in: object, key: "environment", path: "logs[\(index)].environment"),
            release: try optionalTrimmedString(in: object, key: "release", path: "logs[\(index)].release"),
            traceID: try optionalTrimmedString(in: object, key: "trace_id", path: "logs[\(index)].trace_id"),
            spanID: try optionalTrimmedString(in: object, key: "span_id", path: "logs[\(index)].span_id"),
            body: try requireString(in: object, key: "body", path: "logs[\(index)].body"),
            attributes: try optionalAttributes(in: object, key: "attributes", path: "logs[\(index)].attributes")
        )
    }

    private static func decodeEventRecord(from object: [String: Any], index: Int) throws -> EventRecord {
        let typeName = "EventRecord"
        let eventID = try requireNonEmptyString(
            in: object, key: "event_id", typeName: typeName, path: "events[\(index)].event_id")
        let groupID = try requireNonEmptyString(
            in: object, key: "group_id", typeName: typeName, path: "events[\(index)].group_id")
        let timestamp = try requireTimestamp(in: object, key: "timestamp", path: "events[\(index)].timestamp")
        let projectID = try requireNonEmptyString(
            in: object, key: "project_id", typeName: typeName, path: "events[\(index)].project_id")
        let level = try EventLevel.fromWire(
            try requireString(in: object, key: "level", path: "events[\(index)].level"),
            typeName: typeName
        )
        let title = try requireNonEmptyString(
            in: object, key: "title", typeName: typeName, path: "events[\(index)].title")
        let payload = try JSONValue.mapJSONObject(object["payload"], typeName: typeName, field: "payload")
        let exceptions = try DomainMapper.extractExceptions(from: payload)
        let attachments = try decodeAttachments(in: object, eventIndex: index)
        try validateEventSymbolicationFields(in: object, eventIndex: index)

        return EventRecord(
            eventID: eventID,
            groupID: groupID,
            timestamp: timestamp,
            projectID: projectID,
            level: level,
            service: try optionalTrimmedString(in: object, key: "service", path: "events[\(index)].service"),
            serverID: try optionalTrimmedString(in: object, key: "server_id", path: "events[\(index)].server_id"),
            environment: try optionalTrimmedString(
                in: object, key: "environment", path: "events[\(index)].environment"),
            release: try optionalTrimmedString(in: object, key: "release", path: "events[\(index)].release"),
            title: title,
            culprit: try optionalTrimmedString(in: object, key: "culprit", path: "events[\(index)].culprit"),
            exceptionType: try optionalTrimmedString(
                in: object, key: "exception_type", path: "events[\(index)].exception_type"),
            exceptionValue: try optionalTrimmedString(
                in: object, key: "exception_value", path: "events[\(index)].exception_value"),
            exceptions: exceptions,
            traceID: try optionalTrimmedString(in: object, key: "trace_id", path: "events[\(index)].trace_id"),
            tags: try optionalStringMap(in: object, key: "tags", path: "events[\(index)].tags"),
            payload: payload,
            attachments: attachments
        )
    }

    private static func decodeAttachments(
        in eventObject: [String: Any],
        eventIndex: Int
    ) throws -> [AttachmentMetadata] {
        guard let rawValue = eventObject["attachments"], !(rawValue is NSNull) else {
            return []
        }
        guard let rawList = rawValue as? [Any] else {
            throw ObserveError.decodingFailed(
                message: "Type mismatch for 'events[\(eventIndex)].attachments': expected array"
            )
        }
        return try decodeArrayElements(rawList, fieldName: "events[\(eventIndex)].attachments") { object, index in
            try decodeAttachmentMetadata(from: object, eventIndex: eventIndex, attachmentIndex: index)
        }
    }

    private static func decodeAttachmentMetadata(
        from object: [String: Any],
        eventIndex: Int,
        attachmentIndex: Int
    ) throws -> AttachmentMetadata {
        let typeName = "AttachmentMetadata"
        func path(_ key: String) -> String {
            "events[\(eventIndex)].attachments[\(attachmentIndex)].\(key)"
        }

        let attachmentID = try DomainMapper.optionalPositiveID(
            try optionalInt64(in: object, key: "id", path: path("id")),
            typeName: typeName,
            field: "id"
        )
        let sizeBytes = try DomainMapper.requireNonNegative(
            try requireInt64(in: object, key: "size_bytes", path: path("size_bytes")),
            typeName: typeName,
            field: "size_bytes"
        )
        let contentType =
            try optionalTrimmedString(in: object, key: "content_type", path: path("content_type"))
            ?? "application/octet-stream"

        return AttachmentMetadata(
            attachmentID: attachmentID,
            eventID: try requireNonEmptyString(in: object, key: "event_id", typeName: typeName, path: path("event_id")),
            projectID: try requireNonEmptyString(
                in: object, key: "project_id", typeName: typeName, path: path("project_id")),
            timestamp: try requireTimestamp(in: object, key: "timestamp", path: path("timestamp")),
            filename: try requireNonEmptyString(
                in: object, key: "filename", typeName: typeName, path: path("filename")),
            contentType: contentType,
            attachmentType: try optionalTrimmedString(
                in: object, key: "attachment_type", path: path("attachment_type")),
            sizeBytes: sizeBytes,
            sha256: try requireNonEmptyString(in: object, key: "sha256", typeName: typeName, path: path("sha256")),
            relativePath: try optionalTrimmedString(in: object, key: "rel_path", path: path("rel_path"))
        )
    }
}
