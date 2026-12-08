// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Transactions & Traces

    internal static func mapTransactionRecord(
        _ dto: Components.Schemas.TransactionRecord
    ) throws -> TransactionRecord {
        let durationMilliseconds = try requireNonNegativeFiniteDuration(dto.duration_ms)
        let service = optionalNonEmpty(dto.service)
        let traceID = try requireNonEmpty(dto.trace_id, typeName: "TransactionRecord", field: "trace_id")
        let payload = try JSONValue.mapOpenAPIValueObject(
            dto.payload,
            typeName: "TransactionRecord",
            field: "payload"
        )
        let startTimestamp = try resolveTransactionStartTimestamp(
            payload: payload,
            endTimestamp: dto.timestamp,
            durationMilliseconds: durationMilliseconds
        )

        return TransactionRecord(
            eventID: try requireNonEmpty(dto.event_id, typeName: "TransactionRecord", field: "event_id"),
            traceID: traceID,
            spanID: try requireNonEmpty(dto.span_id, typeName: "TransactionRecord", field: "span_id"),
            parentSpanID: extractParentSpanID(from: payload),
            startTimestamp: startTimestamp,
            timestamp: dto.timestamp,
            projectID: try requireNonEmpty(dto.project_id, typeName: "TransactionRecord", field: "project_id"),
            name: try requireNonEmpty(dto.name, typeName: "TransactionRecord", field: "name"),
            operation: optionalNonEmpty(dto.op),
            status: optionalNonEmpty(dto.status).map(SpanStatus.init(wireValue:)),
            durationMilliseconds: durationMilliseconds,
            service: service,
            serverID: optionalNonEmpty(dto.server_id),
            environment: optionalNonEmpty(dto.environment),
            release: optionalNonEmpty(dto.release),
            spanCount: try requireNonNegativeInt(dto.span_count, typeName: "TransactionRecord", field: "span_count"),
            spans: try extractSpans(from: payload, defaultTraceID: traceID, defaultService: service),
            tags: dto.tags?.additionalProperties ?? [:],
            payload: payload
        )
    }

    internal static func mapTransactions(
        _ dto: Components.Schemas.TransactionListResponse
    ) throws -> [TransactionRecord] {
        try dto.transactions.map(mapTransactionRecord)
    }

    internal static func mapTraceBundle(_ dto: Components.Schemas.TraceBundle) throws -> TraceBundle {
        TraceBundle(
            traceID: try requireNonEmpty(dto.trace_id, typeName: "TraceBundle", field: "trace_id"),
            transactions: try dto.transactions.map(mapTransactionRecord),
            logs: try dto.logs.map(mapLogRecord),
            events: try dto.events.map(mapEventRecord)
        )
    }

    // MARK: - Sessions

    internal static func mapSessionRollup(_ dto: Components.Schemas.SessionRollup) throws -> SessionRollup {
        let crashFreeRate = try requireFinite(
            dto.crash_free_rate,
            typeName: "SessionRollup",
            field: "crash_free_rate"
        )
        guard crashFreeRate >= 0 && crashFreeRate <= 1 else {
            throw MappingError(
                typeName: "SessionRollup",
                field: "crash_free_rate",
                reason: "must be within 0.0...1.0 (got \(crashFreeRate))"
            )
        }

        return SessionRollup(
            projectID: try requireNonEmpty(dto.project_id, typeName: "SessionRollup", field: "project_id"),
            bucketHour: dto.bucket_hour,
            release: dto.release,
            environment: dto.environment,
            total: try requireNonNegative(dto.total, typeName: "SessionRollup", field: "total"),
            ok: try requireNonNegative(dto.ok, typeName: "SessionRollup", field: "ok"),
            errored: try requireNonNegative(dto.errored, typeName: "SessionRollup", field: "errored"),
            crashed: try requireNonNegative(dto.crashed, typeName: "SessionRollup", field: "crashed"),
            abnormal: try requireNonNegative(dto.abnormal, typeName: "SessionRollup", field: "abnormal"),
            crashFreeRate: crashFreeRate
        )
    }

    internal static func mapSessions(_ dto: Components.Schemas.SessionListResponse) throws -> [SessionRollup] {
        try dto.sessions.map(mapSessionRollup)
    }

    // MARK: - Alerts

    internal static func mapAlertStatus(_ dto: Components.Schemas.AlertState.statePayload) -> AlertStatus {
        switch dto {
        case .ok:
            return .ok
        case .pending:
            return .pending
        case .firing:
            return .firing
        }
    }

    internal static func mapAlertStatus(_ dto: Components.Schemas.AlertTransition.from_statePayload) -> AlertStatus {
        switch dto {
        case .ok:
            return .ok
        case .pending:
            return .pending
        case .firing:
            return .firing
        }
    }

    internal static func mapAlertStatus(_ dto: Components.Schemas.AlertTransition.to_statePayload) -> AlertStatus {
        switch dto {
        case .ok:
            return .ok
        case .pending:
            return .pending
        case .firing:
            return .firing
        }
    }

    internal static func mapAlertState(_ dto: Components.Schemas.AlertState) throws -> AlertState {
        AlertState(
            ruleID: try requireNonEmpty(dto.rule_id, typeName: "AlertState", field: "rule_id"),
            groupKey: optionalNonEmpty(dto.group_key),
            status: mapAlertStatus(dto.state),
            severity: try AlertSeverity.fromWire(dto.severity, typeName: "AlertState"),
            since: dto.since,
            lastEvaluatedAt: dto.last_eval,
            lastNotifiedAt: dto.last_notified,
            lastValue: try optionalFinite(dto.last_value, typeName: "AlertState", field: "last_value"),
            lastMessage: optionalNonEmpty(dto.last_message)
        )
    }

    internal static func mapAlertTransition(_ dto: Components.Schemas.AlertTransition) throws -> AlertTransition {
        AlertTransition(
            id: try requireNonNegative(dto.id, typeName: "AlertTransition", field: "id"),
            ruleID: try requireNonEmpty(dto.rule_id, typeName: "AlertTransition", field: "rule_id"),
            groupKey: optionalNonEmpty(dto.group_key),
            transitionedAt: dto.transition_at,
            fromStatus: mapAlertStatus(dto.from_state),
            toStatus: mapAlertStatus(dto.to_state),
            value: try optionalFinite(dto.value, typeName: "AlertTransition", field: "value"),
            summary: dto.summary,
            notified: dto.notified,
            notifyError: optionalNonEmpty(dto.notify_error)
        )
    }

    internal static func mapAlertsSnapshot(_ dto: Components.Schemas.AlertsSnapshot) throws -> AlertsSnapshot {
        AlertsSnapshot(
            states: try dto.states.map(mapAlertState),
            history: try dto.history.map(mapAlertTransition)
        )
    }

    // MARK: - Transaction & Span Payload Helpers

    private static func requireNonNegativeFiniteDuration(_ rawMilliseconds: Double) throws -> Double {
        let durationMilliseconds = try requireFinite(
            rawMilliseconds,
            typeName: "TransactionRecord",
            field: "duration_ms"
        )
        guard durationMilliseconds >= 0 else {
            throw MappingError(
                typeName: "TransactionRecord",
                field: "duration_ms",
                reason: "must be non-negative (got \(durationMilliseconds))"
            )
        }
        return durationMilliseconds
    }

    private static func resolveTransactionStartTimestamp(
        payload: [String: JSONValue],
        endTimestamp: Date,
        durationMilliseconds: Double
    ) throws -> Date {
        if let rawStart = payload["start_timestamp"], rawStart != .null {
            return try parseJSONTimestamp(
                rawStart,
                typeName: "TransactionRecord",
                field: "payload.start_timestamp"
            )
        }
        return endTimestamp.addingTimeInterval(-(durationMilliseconds / 1_000))
    }

    private static func extractParentSpanID(from payload: [String: JSONValue]) -> String? {
        guard
            let contexts = payload["contexts"]?.objectValue,
            let traceContext = contexts["trace"]?.objectValue
        else {
            return nil
        }
        return optionalNonEmpty(traceContext["parent_span_id"]?.stringValue)
    }

    private static func extractSpans(
        from payload: [String: JSONValue],
        defaultTraceID: String,
        defaultService: String?
    ) throws -> [TraceSpan] {
        guard let rawSpans = payload["spans"], rawSpans != .null else {
            return []
        }
        guard let spanEntries = rawSpans.arrayValue else {
            throw MappingError(
                typeName: "TransactionRecord",
                field: "payload.spans",
                reason: "expected array of span objects"
            )
        }

        return try spanEntries.enumerated().map { index, entry in
            try mapSpanEntry(
                entry,
                index: index,
                defaultTraceID: defaultTraceID,
                defaultService: defaultService
            )
        }
    }

    private static func mapSpanEntry(
        _ entry: JSONValue,
        index: Int,
        defaultTraceID: String,
        defaultService: String?
    ) throws -> TraceSpan {
        guard let spanObject = entry.objectValue else {
            throw MappingError(typeName: "TraceSpan", field: "payload.spans[\(index)]", reason: "expected span object")
        }
        let fieldPrefix = "payload.spans[\(index)]"
        let spanID = try requireNonEmpty(
            spanObject["span_id"]?.stringValue,
            typeName: "TraceSpan",
            field: "\(fieldPrefix).span_id"
        )
        let (startTimestamp, endTimestamp) = try extractSpanTimestamps(
            from: spanObject,
            fieldPrefix: fieldPrefix
        )
        let attributes = mergeSpanAttributes(from: spanObject)
        let spanService =
            optionalNonEmpty(attributes["service"]?.stringValue)
            ?? optionalNonEmpty(attributes["service.name"]?.stringValue)
            ?? optionalNonEmpty(spanObject["tags"]?.objectValue?["service"]?.stringValue)
            ?? defaultService

        return TraceSpan(
            spanID: spanID,
            parentSpanID: optionalNonEmpty(spanObject["parent_span_id"]?.stringValue),
            traceID: optionalNonEmpty(spanObject["trace_id"]?.stringValue) ?? defaultTraceID,
            operation: optionalNonEmpty(spanObject["op"]?.stringValue),
            description: optionalNonEmpty(spanObject["description"]?.stringValue),
            status: optionalNonEmpty(spanObject["status"]?.stringValue).map(SpanStatus.init(wireValue:)),
            startTimestamp: startTimestamp,
            endTimestamp: endTimestamp,
            service: spanService,
            attributes: attributes
        )
    }

    private static func extractSpanTimestamps(
        from spanObject: [String: JSONValue],
        fieldPrefix: String
    ) throws -> (Date, Date) {
        guard let rawStart = spanObject["start_timestamp"], rawStart != .null else {
            throw MappingError(
                typeName: "TraceSpan",
                field: "\(fieldPrefix).start_timestamp",
                reason: "required span start_timestamp is missing"
            )
        }
        let startTimestamp = try parseJSONTimestamp(
            rawStart,
            typeName: "TraceSpan",
            field: "\(fieldPrefix).start_timestamp"
        )
        guard let rawEnd = spanObject["timestamp"], rawEnd != .null else {
            return (startTimestamp, startTimestamp)
        }
        let endTimestamp = try parseJSONTimestamp(
            rawEnd,
            typeName: "TraceSpan",
            field: "\(fieldPrefix).timestamp"
        )
        guard endTimestamp >= startTimestamp else {
            throw MappingError(
                typeName: "TraceSpan",
                field: "\(fieldPrefix).timestamp",
                reason: "span timestamp must not precede start_timestamp"
            )
        }
        return (startTimestamp, endTimestamp)
    }

    private static func mergeSpanAttributes(from spanObject: [String: JSONValue]) -> [String: JSONValue] {
        var attributes: [String: JSONValue] = [:]
        if let dataObject = spanObject["data"]?.objectValue {
            attributes.merge(dataObject) { _, new in new }
        }
        if let attributeObject = spanObject["attributes"]?.objectValue {
            attributes.merge(attributeObject) { _, new in new }
        }
        return attributes
    }
}
