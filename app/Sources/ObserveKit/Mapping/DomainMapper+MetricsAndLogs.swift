// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DomainMapper {
    // MARK: - Metrics

    internal static func mapMetricType(_ dto: Components.Schemas.MetricNameInfo._typePayload) -> MetricType {
        switch dto {
        case .counter:
            return .counter
        case .gauge:
            return .gauge
        case .distribution:
            return .distribution
        }
    }

    internal static func mapMetricSeriesType(
        _ dto: Components.Schemas.MetricSeriesResult._typePayload
    ) -> MetricType {
        switch dto {
        case .counter:
            return .counter
        case .gauge:
            return .gauge
        case .distribution:
            return .distribution
        }
    }

    internal static func mapMetricAggregationToWire(
        _ aggregation: MetricAggregation
    ) -> Operations.queryMetrics.Input.Query.aggPayloadPayload {
        Operations.queryMetrics.Input.Query.aggPayloadPayload(rawValue: aggregation.rawValue) ?? .avg
    }

    internal static func mapMetricNameInfo(_ dto: Components.Schemas.MetricNameInfo) throws -> MetricNameInfo {
        MetricNameInfo(
            projectID: try requireNonEmpty(dto.project_id, typeName: "MetricNameInfo", field: "project_id"),
            name: try requireNonEmpty(dto.name, typeName: "MetricNameInfo", field: "name"),
            type: mapMetricType(dto._type),
            unit: optionalNonEmpty(dto.unit),
            seriesCount: try requireNonNegativeInt(dto.series, typeName: "MetricNameInfo", field: "series"),
            attributes: dto.attributes?.additionalProperties ?? [:]
        )
    }

    internal static func mapMetricNames(_ dto: Components.Schemas.MetricNameListResponse) throws -> [MetricNameInfo] {
        try dto.metrics.map(mapMetricNameInfo)
    }

    internal static func mapMetricPoint(_ dto: Components.Schemas.MetricPoint) throws -> MetricPoint {
        var values: [String: Double] = [:]
        values.reserveCapacity(dto.values.additionalProperties.count)
        for (key, numericValue) in dto.values.additionalProperties {
            values[key] = try requireFinite(numericValue, typeName: "MetricPoint", field: "values.\(key)")
        }
        return MetricPoint(
            timestamp: dto.timestamp,
            values: values,
            count: try requireNonNegative(dto.count, typeName: "MetricPoint", field: "count")
        )
    }

    internal static func mapMetricSeries(_ dto: Components.Schemas.MetricSeriesResult) throws -> MetricSeries {
        var summary: [String: Double] = [:]
        if let rawSummary = dto.summary?.additionalProperties {
            summary.reserveCapacity(rawSummary.count)
            for (key, numericValue) in rawSummary {
                summary[key] = try requireFinite(numericValue, typeName: "MetricSeries", field: "summary.\(key)")
            }
        }
        return MetricSeries(
            name: try requireNonEmpty(dto.name, typeName: "MetricSeries", field: "name"),
            type: mapMetricSeriesType(dto._type),
            unit: optionalNonEmpty(dto.unit),
            labels: dto.labels?.additionalProperties ?? [:],
            points: try dto.points.map(mapMetricPoint),
            summary: summary
        )
    }

    internal static func mapMetricQueryResult(
        _ dto: Components.Schemas.MetricQueryResult
    ) throws -> MetricQueryResult {
        let name = try requireNonEmpty(dto.name, typeName: "MetricQueryResult", field: "name")
        guard dto.to >= dto.from else {
            throw MappingError(
                typeName: "MetricQueryResult",
                field: "to",
                reason: "end timestamp must not precede start timestamp"
            )
        }
        let stepNanoseconds = try requirePositive(dto.step, typeName: "MetricQueryResult", field: "step")
        return MetricQueryResult(
            name: name,
            from: dto.from,
            to: dto.to,
            step: Double(stepNanoseconds) / 1_000_000_000,
            series: try dto.series.map(mapMetricSeries)
        )
    }

    // MARK: - Logs

    internal static func mapLogRecord(_ dto: Components.Schemas.LogRecord) throws -> LogRecord {
        let recordID = try optionalPositiveID(dto.id, typeName: "LogRecord", field: "id")
        let projectID = try requireNonEmpty(dto.project_id, typeName: "LogRecord", field: "project_id")
        let severity = try requireNonNegativeInt(dto.severity, typeName: "LogRecord", field: "severity")
        let level = try LogLevel.fromWire(level: dto.level, severity: severity, typeName: "LogRecord")
        let attributes = try JSONValue.mapOpenAPIValueDictionary(
            dto.attributes?.additionalProperties,
            typeName: "LogRecord",
            field: "attributes"
        )
        return LogRecord(
            recordID: recordID,
            timestamp: dto.timestamp,
            projectID: projectID,
            level: level,
            severity: severity,
            service: optionalNonEmpty(dto.service),
            serverID: optionalNonEmpty(dto.server_id),
            environment: optionalNonEmpty(dto.environment),
            release: optionalNonEmpty(dto.release),
            traceID: optionalNonEmpty(dto.trace_id),
            spanID: optionalNonEmpty(dto.span_id),
            body: dto.body,
            attributes: attributes
        )
    }

    internal static func mapLogPage(_ dto: Components.Schemas.LogPage) throws -> LogPage {
        LogPage(
            logs: try dto.logs.map(mapLogRecord),
            nextCursor: try mapOpaqueLogCursor(dto.next_cursor, hasMore: dto.has_more),
            hasMore: dto.has_more
        )
    }

    private static func mapOpaqueLogCursor(_ rawCursor: String?, hasMore: Bool) throws -> String? {
        guard let rawCursor else {
            if hasMore {
                throw MappingError(
                    typeName: "LogPage",
                    field: "next_cursor",
                    reason: "has_more is true but next_cursor is missing"
                )
            }
            return nil
        }

        let trimmed = rawCursor.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            if hasMore {
                throw MappingError(
                    typeName: "LogPage",
                    field: "next_cursor",
                    reason: "has_more is true but next_cursor is empty"
                )
            }
            return nil
        }
        return rawCursor
    }

    internal static func mapLogFacetValue(_ dto: Components.Schemas.LogFacetValue) throws -> LogFacetValue {
        guard !dto.value.isEmpty else {
            throw MappingError(
                typeName: "LogFacetValue",
                field: "value",
                reason: "facet value must not be empty"
            )
        }
        let count = try requireNonNegative(dto.count, typeName: "LogFacetValue", field: "count")
        return LogFacetValue(value: dto.value, count: count)
    }

    internal static func mapLogFacetField(_ dto: Components.Schemas.LogFacetField) throws -> LogFacetField {
        let key = try requireNonEmpty(dto.key, typeName: "LogFacetField", field: "key")
        let matchingLogs = try requireNonNegative(
            dto.matching_logs,
            typeName: "LogFacetField",
            field: "matching_logs"
        )
        let field: LogPredicateField
        switch dto.kind {
        case .promoted:
            guard let promoted = LogPromotedField(rawValue: key) else {
                throw MappingError(
                    typeName: "LogFacetField",
                    field: "key",
                    reason: "unrecognized promoted log facet field '\(key)'"
                )
            }
            field = .promoted(promoted)
        case .attribute:
            if let keyError = LogGlob.validateAttributeKey(key) {
                throw MappingError(
                    typeName: "LogFacetField",
                    field: "key",
                    reason: keyError.localizedDescription
                )
            }
            field = .attribute(key)
        }
        let values = try dto.values.map(mapLogFacetValue)
        return LogFacetField(
            field: field,
            matchingLogs: matchingLogs,
            values: values,
            valuesTruncated: dto.values_truncated
        )
    }

    internal static func mapLogFacets(_ dto: Components.Schemas.LogFacetsResponse) throws -> LogFacetsResult {
        guard dto.to >= dto.from else {
            throw MappingError(
                typeName: "LogFacetsResponse",
                field: "to",
                reason: "end timestamp must not precede start timestamp"
            )
        }
        let matchingLogs = try requireNonNegative(
            dto.matching_logs,
            typeName: "LogFacetsResponse",
            field: "matching_logs"
        )
        let mappedFields = try dto.fields.map(mapLogFacetField)
        var seenFieldIDs: Set<String> = []
        for mappedField in mappedFields {
            guard seenFieldIDs.insert(mappedField.id).inserted else {
                throw MappingError(
                    typeName: "LogFacetsResponse",
                    field: "fields",
                    reason: "duplicate facet field '\(mappedField.id)'"
                )
            }
        }
        return LogFacetsResult(
            from: dto.from,
            to: dto.to,
            matchingLogs: matchingLogs,
            fields: mappedFields,
            fieldsTruncated: dto.fields_truncated
        )
    }
}
