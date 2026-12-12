// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Versioned, canonical value-type snapshot of a reusable root Logs filter.
///
/// Persists ONLY project, query text, severity levels, time range, and canonical promoted/attribute
/// predicates (excluding `trace_id`, `issueGroupID`, pagination cursor, pause/scroll/expansion
/// state, live stream state, cached facets, and log results).
public struct SavedLogFilterSnapshot: Sendable, Hashable, Codable {
    public static let currentSchemaVersion = 1

    public let schemaVersion: Int
    public let project: String?
    public let queryText: String
    public let levels: [LogLevel]
    public let timeRange: TimeRange
    public let predicates: [LogPredicate]

    public init(
        schemaVersion: Int = SavedLogFilterSnapshot.currentSchemaVersion,
        project: String? = nil,
        queryText: String = "",
        levels: [LogLevel] = [],
        timeRange: TimeRange = .last15Minutes,
        predicates: [LogPredicate] = []
    ) {
        self.schemaVersion = schemaVersion
        self.project = project
        self.queryText = queryText.trimmingCharacters(in: .whitespacesAndNewlines)
        let levelSet = Set(levels)
        self.levels = LogLevel.allCases.filter { levelSet.contains($0) }
        self.timeRange = timeRange
        self.predicates =
            predicates
            .filter { $0.field != .promoted(.traceID) }
            .sorted()
    }

    /// Produces a deterministic, sorted-key canonical JSON representation for durable storage.
    public func encodeCanonicalJSON() throws -> Data {
        try validate()
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        return try encoder.encode(self)
    }

    /// Validates snapshot invariants fail-closed before persistence or recall.
    public func validate() throws {
        guard schemaVersion == Self.currentSchemaVersion else {
            throw SavedLogFilterStoreError.unsupportedSchemaVersion(schemaVersion)
        }
        switch timeRange {
        case .relative(let duration):
            guard duration.isFinite, duration > 0 else {
                throw SavedLogFilterStoreError.invalidSnapshot(
                    reason: "Relative time range duration must be finite and positive."
                )
            }
        case .absolute(let from, let to):
            guard from <= to else {
                throw SavedLogFilterStoreError.invalidSnapshot(
                    reason: "Absolute time range start must not follow end."
                )
            }
        }
        if let predicateError = LogQueryEncoder.validatePredicates(predicates) {
            throw SavedLogFilterStoreError.invalidSnapshot(reason: predicateError.localizedDescription)
        }
        if predicates.contains(where: { $0.field == .promoted(.traceID) }) {
            throw SavedLogFilterStoreError.invalidSnapshot(
                reason: "Trace ID filters cannot be persisted in reusable saved filters."
            )
        }
    }

    /// Concise default title derived deterministically from the snapshot when a user leaves the
    /// title blank.
    public var defaultTitle: String {
        var parts: [String] = []
        if let project { parts.append("Project: \(project)") }
        if !levels.isEmpty {
            parts.append(levels.map(\.rawValue).joined(separator: ", "))
        }
        if let firstPredicate = predicates.first {
            parts.append(firstPredicate.displayText)
            if predicates.count > 1 {
                parts.append("+\(predicates.count - 1)")
            }
        }
        if !queryText.isEmpty {
            let truncatedQuery =
                queryText.count > 24
                ? "\(queryText.prefix(24))…"
                : queryText
            parts.append("\"\(truncatedQuery)\"")
        }
        if parts.isEmpty {
            return "\(timeRange.shortLabel) logs"
        }
        return parts.joined(separator: " · ")
    }

    /// Full filter summary formatted using production filter syntax for saved-filter rows and previews.
    public var summaryLine: String {
        var segments: [String] = []
        if let project { segments.append("Project: \(project)") }
        if !queryText.isEmpty {
            segments.append("\"\(queryText)\"")
        }
        if !levels.isEmpty {
            segments.append(levels.map(\.rawValue).joined(separator: ", "))
        }
        for predicate in predicates {
            segments.append(predicate.displayText)
        }
        segments.append("\(timeRange.shortLabel) window")
        return segments.joined(separator: " · ")
    }

    /// Decodes a persisted payload while classifying unsupported versions and corrupted payloads
    /// fail-closed instead of substituting defaults.
    public static func decodePayload(
        data: Data,
        storedSchemaVersion: Int
    ) -> SavedLogFilterPayloadState {
        guard storedSchemaVersion == Self.currentSchemaVersion else {
            return .unsupportedVersion(storedSchemaVersion)
        }
        let decoder = JSONDecoder()
        let decoded: SavedLogFilterSnapshot
        do {
            decoded = try decoder.decode(SavedLogFilterSnapshot.self, from: data)
        } catch {
            return .corrupted(reason: "Saved filter payload could not be decoded: \(error.localizedDescription)")
        }
        guard decoded.schemaVersion == Self.currentSchemaVersion else {
            return .unsupportedVersion(decoded.schemaVersion)
        }
        do {
            try decoded.validate()
        } catch let error as SavedLogFilterStoreError {
            switch error {
            case .unsupportedSchemaVersion(let version):
                return .unsupportedVersion(version)
            default:
                return .corrupted(reason: error.localizedDescription)
            }
        } catch {
            return .corrupted(reason: error.localizedDescription)
        }
        return .valid(decoded)
    }

    private enum CodingKeys: String, CodingKey {
        case schemaVersion = "schema_version"
        case project
        case queryText = "query_text"
        case levels
        case timeRange = "time_range"
        case predicates
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let schemaVersion = try container.decode(Int.self, forKey: .schemaVersion)
        let project = try container.decodeIfPresent(String.self, forKey: .project)
        let queryText = try container.decode(String.self, forKey: .queryText)
        let levels = try container.decode([LogLevel].self, forKey: .levels)
        let timeRange = try container.decode(TimeRange.self, forKey: .timeRange)
        let predicates = try container.decode([LogPredicate].self, forKey: .predicates)

        // Preserve duplicate/invalid predicate structure so validate() fails closed rather than silently dropping.
        var seenFields: Set<LogPredicateField> = []
        for predicate in predicates {
            if !seenFields.insert(predicate.field).inserted {
                throw DecodingError.dataCorruptedError(
                    forKey: .predicates,
                    in: container,
                    debugDescription: "Duplicate predicate for field '\(predicate.field.canonicalKey)'."
                )
            }
            if case .promoted(.traceID) = predicate.field {
                throw DecodingError.dataCorruptedError(
                    forKey: .predicates,
                    in: container,
                    debugDescription: "Trace ID predicates are not permitted in saved filters."
                )
            }
        }

        self.schemaVersion = schemaVersion
        self.project = project
        self.queryText = queryText.trimmingCharacters(in: .whitespacesAndNewlines)
        let levelSet = Set(levels)
        self.levels = LogLevel.allCases.filter { levelSet.contains($0) }
        self.timeRange = timeRange
        self.predicates = predicates.sorted()
    }
}

/// Decoded state of a persisted ``SavedLogFilter`` payload.
public enum SavedLogFilterPayloadState: Sendable, Hashable {
    case valid(SavedLogFilterSnapshot)
    case unsupportedVersion(Int)
    case corrupted(reason: String)

    /// Human-readable recovery message when the payload cannot be recalled.
    public var failureDescription: String? {
        switch self {
        case .valid:
            return nil
        case .unsupportedVersion(let version):
            return "Saved with unsupported filter format v\(version). Delete this item or update Observe."
        case .corrupted(let reason):
            return "Saved filter data is damaged (\(reason)). Delete this item and recreate the filter."
        }
    }
}

/// Persisted SwiftData record representing a user-saved root Logs filter scoped to an enrolled
/// server profile ID.
///
/// Stored in its own dedicated SwiftData configuration (`ObserveSavedLogFilters`) isolated from
/// ``SavedMetricQuery``, ``LocalDashboard``, and ``ServerProfile``.
@Model
public final class SavedLogFilter {
    @Attribute(.unique) public var compositeKey: String
    public var id: String
    public var serverID: String
    public var title: String
    public var schemaVersion: Int
    public var payloadData: Data
    public var createdAt: Date
    public var updatedAt: Date

    public static func makeCompositeKey(serverID: String, id: String) -> String {
        "\(serverID)\u{1F}\(id)"
    }

    public init(
        id: String = UUID().uuidString,
        serverID: String,
        title: String,
        schemaVersion: Int = SavedLogFilterSnapshot.currentSchemaVersion,
        payloadData: Data,
        createdAt: Date,
        updatedAt: Date
    ) {
        self.compositeKey = Self.makeCompositeKey(serverID: serverID, id: id)
        self.id = id
        self.serverID = serverID
        self.title = title
        self.schemaVersion = schemaVersion
        self.payloadData = payloadData
        self.createdAt = createdAt
        self.updatedAt = updatedAt
    }
}

/// Dedicated SwiftData schema and `ModelContainer` factory for ``SavedLogFilter`` persistence.
public enum SavedLogFilterContainerFactory: Sendable {
    /// Dedicated SwiftData store name isolated from ``SavedMetricQuery`` and ``ServerProfile``.
    public static let storeName = "ObserveSavedLogFilters"

    public static var schema: Schema {
        Schema([SavedLogFilter.self])
    }

    @MainActor
    private static var cachedPersistentContainer: ModelContainer?

    /// Creates a SwiftData `ModelContainer` for ``SavedLogFilter``.
    ///
    /// Pass `inMemory: true` in unit tests and SwiftUI previews only.
    public static func makeContainer(inMemory: Bool = false) throws -> ModelContainer {
        let configuration = ModelConfiguration(
            storeName,
            schema: schema,
            isStoredInMemoryOnly: inMemory
        )
        return try ModelContainer(for: schema, configurations: [configuration])
    }

    /// Creates a file-backed SwiftData `ModelContainer` at an explicit SQLite store URL.
    public static func makeContainer(url: URL) throws -> ModelContainer {
        let configuration = ModelConfiguration(
            schema: schema,
            url: url
        )
        return try ModelContainer(for: schema, configurations: [configuration])
    }

    /// Returns a process-shared durable `ModelContainer` for root Logs screens.
    ///
    /// Fails closed by throwing when persistent storage cannot be opened; callers must never
    /// silently substitute an ephemeral in-memory store.
    @MainActor
    public static func sharedPersistentContainer() throws -> ModelContainer {
        if let cachedPersistentContainer {
            return cachedPersistentContainer
        }
        let container = try makeContainer(inMemory: false)
        cachedPersistentContainer = container
        return container
    }
}
