// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftData

/// `@MainActor` SwiftData repository persisting ``LocalDashboard`` records scoped by `serverProfileID`.
@MainActor
public final class SwiftDataLocalDashboardRepository: LocalDashboardRepository {
    public let modelContainer: ModelContainer
    private let modelContext: ModelContext

    public init(modelContainer: ModelContainer) {
        self.modelContainer = modelContainer
        self.modelContext = ModelContext(modelContainer)
        self.modelContext.autosaveEnabled = false
    }

    /// Opens a repository bound to the shared durable on-device container. Fails closed if unavailable.
    public static func openSharedPersistent() throws -> SwiftDataLocalDashboardRepository {
        SwiftDataLocalDashboardRepository(
            modelContainer: try LocalDashboardContainerFactory.sharedPersistentContainer()
        )
    }

    /// Opens a file-backed repository at an explicit SQLite URL. Fails closed if unavailable.
    public static func open(url: URL) throws -> SwiftDataLocalDashboardRepository {
        SwiftDataLocalDashboardRepository(
            modelContainer: try LocalDashboardContainerFactory.makeContainer(url: url)
        )
    }

    public func fetchDashboards(forServerProfileID serverProfileID: String) throws -> [LocalDashboardRecord] {
        let targetProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let descriptor = FetchDescriptor<LocalDashboard>(
            predicate: #Predicate<LocalDashboard> { record in
                record.serverProfileID == targetProfileID
            },
            sortBy: [
                SortDescriptor(\LocalDashboard.createdAt, order: .forward),
                SortDescriptor(\LocalDashboard.stableID, order: .forward),
            ]
        )
        return try modelContext.fetch(descriptor).map(Self.record(from:))
    }

    public func fetchDashboard(
        serverProfileID: String,
        stableID: String,
        isBuiltInOverride: Bool
    ) throws -> LocalDashboardRecord? {
        let validProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let validStableID = try LocalDashboardValidation.requireIdentifier(
            stableID,
            error: .invalidStableID
        )
        return try fetchModel(
            serverProfileID: validProfileID,
            stableID: validStableID,
            isBuiltInOverride: isBuiltInOverride
        ).map(Self.record(from:))
    }

    @discardableResult
    public func upsertDashboard(
        serverProfileID: String,
        stableID: String,
        rawJSON: Data,
        isBuiltInOverride: Bool,
        now: Date
    ) throws -> LocalDashboardRecord {
        let validated = try LocalDashboardValidation.validateUpsert(
            serverProfileID: serverProfileID,
            stableID: stableID,
            rawJSON: rawJSON,
            isBuiltInOverride: isBuiltInOverride
        )

        do {
            if let existing = try fetchModel(
                serverProfileID: validated.serverProfileID,
                stableID: validated.stableID,
                isBuiltInOverride: validated.isBuiltInOverride
            ) {
                existing.dashboardName = validated.dashboardName
                existing.title = validated.title
                existing.rawJSON = validated.canonicalRawJSON
                existing.updatedAt = now
                try modelContext.save()
                return Self.record(from: existing)
            }

            let created = LocalDashboard(
                stableID: validated.stableID,
                serverProfileID: validated.serverProfileID,
                dashboardName: validated.dashboardName,
                title: validated.title,
                rawJSON: validated.canonicalRawJSON,
                createdAt: now,
                updatedAt: now,
                isBuiltInOverride: validated.isBuiltInOverride
            )
            modelContext.insert(created)
            try modelContext.save()
            return Self.record(from: created)
        } catch {
            modelContext.rollback()
            throw error
        }
    }

    public func deleteDashboard(serverProfileID: String, stableID: String) throws {
        let validProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let validStableID = try LocalDashboardValidation.requireIdentifier(
            stableID,
            error: .invalidStableID
        )

        let localKey = LocalDashboard.makeCompositeKey(
            serverProfileID: validProfileID,
            stableID: validStableID,
            isBuiltInOverride: false
        )
        let localMatches = try fetchModels(compositeKey: localKey)

        if localMatches.isEmpty {
            if BuiltInDashboards.isBuiltIn(validStableID) {
                throw LocalDashboardRepositoryError.cannotDeleteBuiltIn(stableID: validStableID)
            }
            return
        }

        try deleteModels(localMatches)
    }

    @discardableResult
    public func resetBuiltInOverride(serverProfileID: String, builtInID: String) throws -> Bool {
        let validProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let validBuiltInID = try LocalDashboardValidation.requireIdentifier(
            builtInID,
            error: .invalidStableID
        )
        guard BuiltInDashboards.isBuiltIn(validBuiltInID) else {
            throw LocalDashboardRepositoryError.invalidBuiltInOverride(
                stableID: validBuiltInID,
                documentDashboard: nil
            )
        }

        let overrideKey = LocalDashboard.makeCompositeKey(
            serverProfileID: validProfileID,
            stableID: validBuiltInID,
            isBuiltInOverride: true
        )
        let matches = try fetchModels(compositeKey: overrideKey)
        guard !matches.isEmpty else {
            return false
        }

        try deleteModels(matches)
        return true
    }

    public func deleteAllDashboards(forServerProfileID serverProfileID: String) throws {
        let targetProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let descriptor = FetchDescriptor<LocalDashboard>(
            predicate: #Predicate<LocalDashboard> { record in
                record.serverProfileID == targetProfileID
            }
        )
        let matches = try modelContext.fetch(descriptor)
        guard !matches.isEmpty else {
            return
        }
        try deleteModels(matches)
    }

    private func deleteModels(_ matches: [LocalDashboard]) throws {
        do {
            for match in matches {
                modelContext.delete(match)
            }
            try modelContext.save()
        } catch {
            modelContext.rollback()
            throw error
        }
    }

    private func fetchModel(
        serverProfileID: String,
        stableID: String,
        isBuiltInOverride: Bool
    ) throws -> LocalDashboard? {
        let key = LocalDashboard.makeCompositeKey(
            serverProfileID: serverProfileID,
            stableID: stableID,
            isBuiltInOverride: isBuiltInOverride
        )
        var descriptor = FetchDescriptor<LocalDashboard>(
            predicate: #Predicate<LocalDashboard> { record in
                record.compositeKey == key
            }
        )
        descriptor.fetchLimit = 1
        return try modelContext.fetch(descriptor).first
    }

    private func fetchModels(compositeKey: String) throws -> [LocalDashboard] {
        let key = compositeKey
        let descriptor = FetchDescriptor<LocalDashboard>(
            predicate: #Predicate<LocalDashboard> { record in
                record.compositeKey == key
            }
        )
        return try modelContext.fetch(descriptor)
    }

    private static func record(from model: LocalDashboard) -> LocalDashboardRecord {
        LocalDashboardRecord(
            stableID: model.stableID,
            serverProfileID: model.serverProfileID,
            dashboardName: model.dashboardName,
            title: model.title,
            rawJSON: model.rawJSON,
            createdAt: model.createdAt,
            updatedAt: model.updatedAt,
            isBuiltInOverride: model.isBuiltInOverride
        )
    }
}
