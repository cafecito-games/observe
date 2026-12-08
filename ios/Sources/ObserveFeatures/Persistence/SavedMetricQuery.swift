// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Persisted SwiftData record representing a user-saved metric explorer query scoped to an
/// enrolled server profile ID.
///
/// Stored in its own dedicated SwiftData configuration (`ObserveSavedMetricQueries`) so it stays
/// isolated from ``ServerProfile`` persistence and schema evolution.
@Model
public final class SavedMetricQuery {
    @Attribute(.unique) public var id: String
    public var serverID: String
    public var title: String
    public var project: String?
    public var metricName: String
    public var aggregationRawValues: [String]
    public var groupBy: [String]
    public var whereFiltersData: Data
    public var topK: Int?
    public var timeRangeData: Data
    public var stepOverride: TimeInterval?
    public var createdAt: Date
    public var updatedAt: Date

    public init(
        id: String = UUID().uuidString,
        serverID: String,
        title: String,
        project: String? = nil,
        metricName: String,
        aggregationRawValues: [String],
        groupBy: [String],
        whereFiltersData: Data,
        topK: Int? = nil,
        timeRangeData: Data,
        stepOverride: TimeInterval? = nil,
        createdAt: Date,
        updatedAt: Date
    ) {
        self.id = id
        self.serverID = serverID
        self.title = title
        self.project = project
        self.metricName = metricName
        self.aggregationRawValues = aggregationRawValues
        self.groupBy = groupBy
        self.whereFiltersData = whereFiltersData
        self.topK = topK
        self.timeRangeData = timeRangeData
        self.stepOverride = stepOverride
        self.createdAt = createdAt
        self.updatedAt = updatedAt
    }

    /// Reconstructs the canonical ``MetricExplorerQuery`` from this SwiftData model.
    public func toExplorerQuery() -> MetricExplorerQuery {
        let decoder = JSONDecoder()
        let decodedAggregations = aggregationRawValues.compactMap(MetricAggregation.init(rawValue:))
        let decodedWhere = (try? decoder.decode([String: String].self, from: whereFiltersData)) ?? [:]
        let decodedTimeRange = (try? decoder.decode(TimeRange.self, from: timeRangeData)) ?? .last1Hour

        return MetricExplorerQuery(
            project: project,
            metricName: metricName,
            aggregations: decodedAggregations.isEmpty ? [.avg] : decodedAggregations,
            groupBy: groupBy,
            whereFilters: decodedWhere,
            topK: topK,
            timeRange: decodedTimeRange,
            stepOverride: stepOverride
        )
    }

    /// Updates all query columns in place from `query`.
    public func apply(title: String, query: MetricExplorerQuery, updatedAt: Date) throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]

        self.title = title
        self.project = query.project
        self.metricName = query.metricName
        self.aggregationRawValues = query.aggregations.map(\.rawValue)
        self.groupBy = query.groupBy
        self.whereFiltersData = try encoder.encode(query.whereFilters)
        self.topK = query.topK
        self.timeRangeData = try encoder.encode(query.timeRange)
        self.stepOverride = query.stepOverride
        self.updatedAt = updatedAt
    }
}

/// Dedicated SwiftData schema and `ModelContainer` factory for ``SavedMetricQuery`` persistence.
public enum SavedMetricQueryContainerFactory: Sendable {
    /// Dedicated SwiftData store name isolated from ``ServerProfile``.
    public static let storeName = "ObserveSavedMetricQueries"

    public static var schema: Schema {
        Schema([SavedMetricQuery.self])
    }

    @MainActor
    private static var cachedPersistentContainer: ModelContainer?

    /// Creates a SwiftData `ModelContainer` for ``SavedMetricQuery``.
    ///
    /// Pass `inMemory: true` in unit tests and SwiftUI previews.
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

    /// Returns a process-shared durable `ModelContainer` for runtime Metrics screens so root and
    /// pushed query views observe the same saved-query store.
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
