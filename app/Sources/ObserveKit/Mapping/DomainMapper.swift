// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Hand-written, one-directional mapping from generated OpenAPI wire DTOs into public `Sendable` domain models.
internal enum DomainMapper {
    // MARK: - Validation helpers

    internal static func requireNonEmpty(
        _ value: String?,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> String {
        guard let raw = value else {
            throw MappingError(typeName: typeName, field: field(), reason: "required field is missing")
        }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw MappingError(typeName: typeName, field: field(), reason: "required field must not be empty")
        }
        return trimmed
    }

    internal static func optionalNonEmpty(_ value: String?) -> String? {
        guard let raw = value else {
            return nil
        }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    internal static func requireNonNegative(
        _ value: Int64,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Int64 {
        guard value >= 0 else {
            throw MappingError(typeName: typeName, field: field(), reason: "must be non-negative (got \(value))")
        }
        return value
    }

    internal static func requireNonNegativeInt(
        _ value: Int64,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Int {
        guard value >= 0, let converted = Int(exactly: value) else {
            throw MappingError(typeName: typeName, field: field(), reason: "must be non-negative (got \(value))")
        }
        return converted
    }

    internal static func requirePositive(
        _ value: Int64,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Int64 {
        guard value > 0 else {
            throw MappingError(typeName: typeName, field: field(), reason: "must be positive (got \(value))")
        }
        return value
    }

    internal static func optionalPositiveID(
        _ value: Int64?,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Int64? {
        guard let value else {
            return nil
        }
        if value == 0 {
            return nil
        }
        guard value > 0 else {
            throw MappingError(typeName: typeName, field: field(), reason: "must be non-negative (got \(value))")
        }
        return value
    }

    internal static func requireFinite(
        _ value: Double,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Double {
        guard value.isFinite else {
            throw MappingError(typeName: typeName, field: field(), reason: "must be a finite number")
        }
        return value
    }

    internal static func optionalFinite(
        _ value: Double?,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Double? {
        guard let value else {
            return nil
        }
        return try requireFinite(value, typeName: typeName, field: field())
    }

    internal static func parseJSONTimestamp(
        _ value: JSONValue,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Date {
        switch value {
        case .string(let rawString):
            if let parsed = ObserveDateTranscoder.parseRFC3339(rawString) {
                return parsed
            }
            let transcoder = ObserveDateTranscoder()
            do {
                return try transcoder.decode(rawString)
            } catch {
                throw MappingError(
                    typeName: typeName,
                    field: field(),
                    reason: "invalid RFC 3339 timestamp '\(rawString)'"
                )
            }
        case .double(let numericValue):
            return try decodeEpochSeconds(numericValue, typeName: typeName, field: field())
        case .integer(let integerValue):
            return try decodeEpochSeconds(Double(integerValue), typeName: typeName, field: field())
        default:
            throw MappingError(
                typeName: typeName,
                field: field(),
                reason: "expected RFC 3339 string or Unix epoch number"
            )
        }
    }

    private static func decodeEpochSeconds(
        _ rawSeconds: Double,
        typeName: String,
        field: @autoclosure () -> String
    ) throws -> Date {
        guard rawSeconds.isFinite, rawSeconds > 0 else {
            throw MappingError(
                typeName: typeName,
                field: field(),
                reason: "invalid Unix timestamp '\(rawSeconds)'"
            )
        }
        let normalizedSeconds = rawSeconds > 1e12 ? rawSeconds / 1_000 : rawSeconds
        return Date(timeIntervalSince1970: normalizedSeconds)
    }

    // MARK: - Health & System

    internal static func mapHealth(_ dto: Components.Schemas.HealthResponse) -> HealthStatus {
        switch dto.status {
        case .ok:
            return .ok
        }
    }

    internal static func mapReadiness(_ status: ReadyzStatus) -> ReadinessStatus {
        switch status {
        case .ready:
            return .ready
        case .notReady:
            return .notReady
        }
    }

    internal static func mapPartition(_ dto: Components.Schemas.PartitionInfo) throws -> PartitionInfo {
        PartitionInfo(
            day: try requireNonEmpty(dto.day, typeName: "PartitionInfo", field: "day"),
            path: try requireNonEmpty(dto.path, typeName: "PartitionInfo", field: "path"),
            sizeBytes: try requireNonNegative(dto.size_bytes, typeName: "PartitionInfo", field: "size_bytes"),
            isSealed: dto.sealed,
            isArchived: dto.archived
        )
    }

    internal static func mapServerStats(_ dto: Components.Schemas.ServerStats) throws -> ServerStats {
        func count64(_ value: Int64, _ field: String) throws -> Int64 {
            try requireNonNegative(value, typeName: "ServerStats", field: field)
        }
        func count(_ value: Int64, _ field: String) throws -> Int {
            try requireNonNegativeInt(value, typeName: "ServerStats", field: field)
        }

        return ServerStats(
            uptimeSeconds: try count64(dto.uptime_seconds, "uptime_seconds"),
            envelopesAccepted: try count64(dto.envelopes_accepted, "envelopes_accepted"),
            envelopesRejected: try count64(dto.envelopes_rejected, "envelopes_rejected"),
            metricsIngested: try count64(dto.metrics_ingested, "metrics_ingested"),
            logsIngested: try count64(dto.logs_ingested, "logs_ingested"),
            eventsIngested: try count64(dto.events_ingested, "events_ingested"),
            attachmentsStored: try count64(dto.attachments_stored, "attachments_stored"),
            feedbackIngested: try count64(dto.feedback_ingested, "feedback_ingested"),
            transactionsStored: try count64(dto.transactions_stored, "transactions_stored"),
            sessionsIngested: try count64(dto.sessions_ingested, "sessions_ingested"),
            sdkDiscardedEvents: try count64(dto.sdk_discarded_events, "sdk_discarded_events"),
            unknownItems: try count64(dto.unknown_items, "unknown_items"),
            droppedOnBackpressure: try count64(dto.dropped_on_backpressure, "dropped_on_backpressure"),
            queueDepth: try count(dto.queue_depth, "queue_depth"),
            seriesCount: try count(dto.series_count, "series_count"),
            totalDiskBytes: try count64(dto.total_disk_bytes, "total_disk_bytes"),
            partitions: try dto.partitions.map(mapPartition)
        )
    }

    internal static func mapProject(_ dto: Components.Schemas.ProjectSummary) throws -> ProjectSummary {
        ProjectSummary(
            id: try requireNonEmpty(dto.id, typeName: "ProjectSummary", field: "id"),
            slug: try requireNonEmpty(dto.slug, typeName: "ProjectSummary", field: "slug"),
            system: dto.system ?? false,
            stripIP: dto.strip_ip,
            allowedOrigins: dto.allowed_origins ?? [],
            gitHubRepo: optionalNonEmpty(dto.github_repo),
            gitHubConfigured: dto.github_configured
        )
    }

    internal static func mapProjects(_ dto: Components.Schemas.ProjectListResponse) throws -> [ProjectSummary] {
        try dto.projects.map(mapProject)
    }
}
