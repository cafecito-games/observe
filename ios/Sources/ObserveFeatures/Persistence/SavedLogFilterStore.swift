// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Value-type record representing a persisted ``SavedLogFilter`` safe to pass across UI states
/// and tests.
///
/// Corrupted or unsupported-version records remain visible with ``payloadState`` carrying the
/// failure reason so users can inspect the error and delete the damaged entry without recalling it.
public struct SavedLogFilterRecord: Sendable, Hashable, Identifiable {
    public let id: String
    public let serverID: String
    public let title: String
    public let schemaVersion: Int
    public let payloadState: SavedLogFilterPayloadState
    public let createdAt: Date
    public let updatedAt: Date

    public init(
        id: String,
        serverID: String,
        title: String,
        schemaVersion: Int = SavedLogFilterSnapshot.currentSchemaVersion,
        payloadState: SavedLogFilterPayloadState,
        createdAt: Date,
        updatedAt: Date
    ) {
        self.id = id
        self.serverID = serverID
        self.title = title
        self.schemaVersion = schemaVersion
        self.payloadState = payloadState
        self.createdAt = createdAt
        self.updatedAt = updatedAt
    }

    public init(
        id: String,
        serverID: String,
        title: String,
        snapshot: SavedLogFilterSnapshot,
        createdAt: Date,
        updatedAt: Date
    ) {
        self.init(
            id: id,
            serverID: serverID,
            title: title,
            schemaVersion: snapshot.schemaVersion,
            payloadState: .valid(snapshot),
            createdAt: createdAt,
            updatedAt: updatedAt
        )
    }

    /// Valid decoded snapshot, or `nil` if the payload is corrupted or uses an unsupported version.
    public var snapshot: SavedLogFilterSnapshot? {
        if case .valid(let snapshot) = payloadState {
            return snapshot
        }
        return nil
    }

    /// Whether this record can safely be recalled into the active Logs filter.
    public var isRecallable: Bool {
        snapshot != nil
    }
}

/// Typed fail-closed errors thrown by ``SavedLogFilterStoring`` implementations.
public enum SavedLogFilterStoreError: Error, Sendable, Hashable, LocalizedError {
    case invalidServerID
    case invalidRecordID
    case recordNotFound(id: String)
    case unsupportedSchemaVersion(Int)
    case invalidSnapshot(reason: String)
    case storageUnavailable(message: String)

    public var errorDescription: String? {
        switch self {
        case .invalidServerID:
            return "Active server ID is required to access saved log filters."
        case .invalidRecordID:
            return "Saved log filter ID must be a non-empty identifier."
        case .recordNotFound(let id):
            return "Saved log filter '\(id)' was not found for this server."
        case .unsupportedSchemaVersion(let version):
            return "Unsupported saved log filter schema version v\(version)."
        case .invalidSnapshot(let reason):
            return "Cannot save log filter: \(reason)"
        case .storageUnavailable(let message):
            return "Saved log filters storage unavailable: \(message)"
        }
    }
}

/// Injectable persistence seam for listing, saving, renaming, and deleting per-server saved log
/// filters.
@MainActor
public protocol SavedLogFilterStoring: AnyObject {
    func fetchFilters(forServerID serverID: String) throws -> [SavedLogFilterRecord]

    @discardableResult
    func saveFilter(
        title: String,
        snapshot: SavedLogFilterSnapshot,
        serverID: String,
        id: String,
        now: Date
    ) throws -> SavedLogFilterRecord

    @discardableResult
    func renameFilter(
        id: String,
        serverID: String,
        title: String,
        now: Date
    ) throws -> SavedLogFilterRecord

    func deleteFilter(id: String, serverID: String) throws
}

extension SavedLogFilterStoring {
    @discardableResult
    public func saveFilter(
        title: String,
        snapshot: SavedLogFilterSnapshot,
        serverID: String,
        now: Date = Date()
    ) throws -> SavedLogFilterRecord {
        try saveFilter(
            title: title,
            snapshot: snapshot,
            serverID: serverID,
            id: UUID().uuidString,
            now: now
        )
    }
}

/// SwiftData-backed repository persisting ``SavedLogFilter`` records strictly scoped by `serverID`.
@MainActor
public final class SwiftDataSavedLogFilterStore: SavedLogFilterStoring {
    public let modelContainer: ModelContainer
    private let modelContext: ModelContext

    public init(modelContainer: ModelContainer) {
        self.modelContainer = modelContainer
        self.modelContext = ModelContext(modelContainer)
        self.modelContext.autosaveEnabled = false
    }

    /// Opens the shared durable on-device store or throws fail-closed if unavailable.
    public static func openSharedPersistent() throws -> SwiftDataSavedLogFilterStore {
        SwiftDataSavedLogFilterStore(
            modelContainer: try SavedLogFilterContainerFactory.sharedPersistentContainer()
        )
    }

    public func fetchFilters(forServerID serverID: String) throws -> [SavedLogFilterRecord] {
        let validServerID = try Self.requireNonEmptyIdentifier(serverID, error: .invalidServerID)
        let descriptor = FetchDescriptor<SavedLogFilter>(
            predicate: #Predicate<SavedLogFilter> { record in
                record.serverID == validServerID
            },
            sortBy: [
                SortDescriptor(\SavedLogFilter.updatedAt, order: .reverse),
                SortDescriptor(\SavedLogFilter.createdAt, order: .reverse),
                SortDescriptor(\SavedLogFilter.id, order: .forward),
            ]
        )
        return try modelContext.fetch(descriptor).map(Self.record(from:))
    }

    @discardableResult
    public func saveFilter(
        title: String,
        snapshot: SavedLogFilterSnapshot,
        serverID: String,
        id: String = UUID().uuidString,
        now: Date = Date()
    ) throws -> SavedLogFilterRecord {
        let validServerID = try Self.requireNonEmptyIdentifier(serverID, error: .invalidServerID)
        let validID = try Self.requireNonEmptyIdentifier(id, error: .invalidRecordID)
        let payloadData = try snapshot.encodeCanonicalJSON()
        let resolvedTitle = Self.resolveTitle(title, fallback: snapshot.defaultTitle)

        do {
            if let existing = try fetchModel(id: validID, serverID: validServerID) {
                existing.title = resolvedTitle
                existing.schemaVersion = snapshot.schemaVersion
                existing.payloadData = payloadData
                existing.updatedAt = now
                try modelContext.save()
                return Self.record(from: existing)
            }

            let created = SavedLogFilter(
                id: validID,
                serverID: validServerID,
                title: resolvedTitle,
                schemaVersion: snapshot.schemaVersion,
                payloadData: payloadData,
                createdAt: now,
                updatedAt: now
            )
            modelContext.insert(created)
            try modelContext.save()
            return Self.record(from: created)
        } catch {
            modelContext.rollback()
            throw error
        }
    }

    @discardableResult
    public func renameFilter(
        id: String,
        serverID: String,
        title: String,
        now: Date = Date()
    ) throws -> SavedLogFilterRecord {
        let validServerID = try Self.requireNonEmptyIdentifier(serverID, error: .invalidServerID)
        let validID = try Self.requireNonEmptyIdentifier(id, error: .invalidRecordID)

        guard let existing = try fetchModel(id: validID, serverID: validServerID) else {
            throw SavedLogFilterStoreError.recordNotFound(id: validID)
        }

        let currentRecord = Self.record(from: existing)
        let fallbackTitle = currentRecord.snapshot?.defaultTitle ?? existing.title
        let resolvedTitle = Self.resolveTitle(title, fallback: fallbackTitle)

        do {
            existing.title = resolvedTitle
            existing.updatedAt = now
            try modelContext.save()
            return Self.record(from: existing)
        } catch {
            modelContext.rollback()
            throw error
        }
    }

    public func deleteFilter(id: String, serverID: String) throws {
        let validServerID = try Self.requireNonEmptyIdentifier(serverID, error: .invalidServerID)
        let validID = try Self.requireNonEmptyIdentifier(id, error: .invalidRecordID)

        let key = SavedLogFilter.makeCompositeKey(serverID: validServerID, id: validID)
        let descriptor = FetchDescriptor<SavedLogFilter>(
            predicate: #Predicate<SavedLogFilter> { record in
                record.compositeKey == key
            }
        )
        let matches = try modelContext.fetch(descriptor)
        guard !matches.isEmpty else {
            return
        }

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

    private func fetchModel(id: String, serverID: String) throws -> SavedLogFilter? {
        let key = SavedLogFilter.makeCompositeKey(serverID: serverID, id: id)
        var descriptor = FetchDescriptor<SavedLogFilter>(
            predicate: #Predicate<SavedLogFilter> { record in
                record.compositeKey == key
            }
        )
        descriptor.fetchLimit = 1
        return try modelContext.fetch(descriptor).first
    }

    private static func record(from model: SavedLogFilter) -> SavedLogFilterRecord {
        let payloadState = SavedLogFilterSnapshot.decodePayload(
            data: model.payloadData,
            storedSchemaVersion: model.schemaVersion
        )
        return SavedLogFilterRecord(
            id: model.id,
            serverID: model.serverID,
            title: model.title,
            schemaVersion: model.schemaVersion,
            payloadState: payloadState,
            createdAt: model.createdAt,
            updatedAt: model.updatedAt
        )
    }

    private static func requireNonEmptyIdentifier(
        _ raw: String,
        error: SavedLogFilterStoreError
    ) throws -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed == raw else {
            throw error
        }
        return trimmed
    }

    private static func resolveTitle(_ raw: String, fallback: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? fallback : trimmed
    }
}
