// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Value-type snapshot of a persisted ``SavedMetricQuery`` safe to pass across UI states and tests.
public struct SavedMetricQueryRecord: Sendable, Hashable, Identifiable {
    public let id: String
    public let serverID: String
    public let title: String
    public let query: MetricExplorerQuery
    public let createdAt: Date
    public let updatedAt: Date

    public init(
        id: String,
        serverID: String,
        title: String,
        query: MetricExplorerQuery,
        createdAt: Date,
        updatedAt: Date
    ) {
        self.id = id
        self.serverID = serverID
        self.title = title
        self.query = query
        self.createdAt = createdAt
        self.updatedAt = updatedAt
    }
}

/// Injectable persistence seam for saving, listing, and deleting metric explorer queries.
@MainActor
public protocol SavedMetricQueryStoring {
    func fetchQueries(forServerID serverID: String) throws -> [SavedMetricQueryRecord]

    @discardableResult
    func saveQuery(
        title: String,
        query: MetricExplorerQuery,
        serverID: String,
        id: String,
        now: Date
    ) throws -> SavedMetricQueryRecord

    func deleteQuery(id: String) throws
}

extension SavedMetricQueryStoring {
    @discardableResult
    public func saveQuery(
        title: String,
        query: MetricExplorerQuery,
        serverID: String,
        now: Date = Date()
    ) throws -> SavedMetricQueryRecord {
        try saveQuery(
            title: title,
            query: query,
            serverID: serverID,
            id: UUID().uuidString,
            now: now
        )
    }
}

/// SwiftData-backed repository persisting ``SavedMetricQuery`` records scoped by `serverID`.
@MainActor
public final class SwiftDataSavedMetricQueryStore: SavedMetricQueryStoring {
    public let modelContainer: ModelContainer
    private let modelContext: ModelContext

    public init(modelContainer: ModelContainer) {
        self.modelContainer = modelContainer
        self.modelContext = ModelContext(modelContainer)
    }

    public func fetchQueries(forServerID serverID: String) throws -> [SavedMetricQueryRecord] {
        let descriptor = FetchDescriptor<SavedMetricQuery>(
            predicate: #Predicate<SavedMetricQuery> { record in
                record.serverID == serverID
            },
            sortBy: [
                SortDescriptor(\SavedMetricQuery.updatedAt, order: .reverse),
                SortDescriptor(\SavedMetricQuery.createdAt, order: .reverse),
            ]
        )
        return try modelContext.fetch(descriptor).map(Self.record(from:))
    }

    @discardableResult
    public func saveQuery(
        title: String,
        query: MetricExplorerQuery,
        serverID: String,
        id: String = UUID().uuidString,
        now: Date = Date()
    ) throws -> SavedMetricQueryRecord {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTitle = trimmedTitle.isEmpty ? query.metricName : trimmedTitle

        let existingDescriptor = FetchDescriptor<SavedMetricQuery>(
            predicate: #Predicate<SavedMetricQuery> { record in
                record.id == id
            }
        )
        if let existing = try modelContext.fetch(existingDescriptor).first {
            existing.serverID = serverID
            try existing.apply(title: resolvedTitle, query: query, updatedAt: now)
            try modelContext.save()
            return Self.record(from: existing)
        }

        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let whereData = try encoder.encode(query.whereFilters)
        let timeRangeData = try encoder.encode(query.timeRange)

        let record = SavedMetricQuery(
            id: id,
            serverID: serverID,
            title: resolvedTitle,
            project: query.project,
            metricName: query.metricName,
            aggregationRawValues: query.aggregations.map(\.rawValue),
            groupBy: query.groupBy,
            whereFiltersData: whereData,
            topK: query.topK,
            timeRangeData: timeRangeData,
            stepOverride: query.stepOverride,
            createdAt: now,
            updatedAt: now
        )
        modelContext.insert(record)
        try modelContext.save()
        return Self.record(from: record)
    }

    public func deleteQuery(id: String) throws {
        let descriptor = FetchDescriptor<SavedMetricQuery>(
            predicate: #Predicate<SavedMetricQuery> { record in
                record.id == id
            }
        )
        let matches = try modelContext.fetch(descriptor)
        for match in matches {
            modelContext.delete(match)
        }
        try modelContext.save()
    }

    private static func record(from model: SavedMetricQuery) -> SavedMetricQueryRecord {
        SavedMetricQueryRecord(
            id: model.id,
            serverID: model.serverID,
            title: model.title,
            query: model.toExplorerQuery(),
            createdAt: model.createdAt,
            updatedAt: model.updatedAt
        )
    }
}

/// Lightweight in-memory fallback store used when persistent SwiftData storage is unavailable or
/// in SwiftUI previews.
@MainActor
public final class InMemorySavedMetricQueryStore: SavedMetricQueryStoring {
    private var records: [SavedMetricQueryRecord]

    public init(initialRecords: [SavedMetricQueryRecord] = []) {
        self.records = initialRecords
    }

    public func fetchQueries(forServerID serverID: String) throws -> [SavedMetricQueryRecord] {
        records
            .filter { $0.serverID == serverID }
            .sorted { lhs, rhs in
                if lhs.updatedAt != rhs.updatedAt {
                    return lhs.updatedAt > rhs.updatedAt
                }
                return lhs.createdAt > rhs.createdAt
            }
    }

    @discardableResult
    public func saveQuery(
        title: String,
        query: MetricExplorerQuery,
        serverID: String,
        id: String = UUID().uuidString,
        now: Date = Date()
    ) throws -> SavedMetricQueryRecord {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTitle = trimmedTitle.isEmpty ? query.metricName : trimmedTitle
        let existingCreatedAt = records.first(where: { $0.id == id })?.createdAt ?? now
        let updated = SavedMetricQueryRecord(
            id: id,
            serverID: serverID,
            title: resolvedTitle,
            query: query,
            createdAt: existingCreatedAt,
            updatedAt: now
        )
        records.removeAll { $0.id == id }
        records.append(updated)
        return updated
    }

    public func deleteQuery(id: String) throws {
        records.removeAll { $0.id == id }
    }
}
