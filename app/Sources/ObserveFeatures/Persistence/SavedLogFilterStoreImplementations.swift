// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Fail-closed store used when the durable SwiftData container cannot be opened at runtime.
///
/// Never simulates persistence in memory; every operation throws
/// ``SavedLogFilterStoreError/storageUnavailable(message:)``.
@MainActor
public final class FailingSavedLogFilterStore: SavedLogFilterStoring {
    public let message: String

    public init(message: String) {
        self.message = message
    }

    public func fetchFilters(forServerID serverID: String) throws -> [SavedLogFilterRecord] {
        throw SavedLogFilterStoreError.storageUnavailable(message: message)
    }

    @discardableResult
    public func saveFilter(
        title: String,
        snapshot: SavedLogFilterSnapshot,
        serverID: String,
        id: String,
        now: Date
    ) throws -> SavedLogFilterRecord {
        throw SavedLogFilterStoreError.storageUnavailable(message: message)
    }

    @discardableResult
    public func renameFilter(
        id: String,
        serverID: String,
        title: String,
        now: Date
    ) throws -> SavedLogFilterRecord {
        throw SavedLogFilterStoreError.storageUnavailable(message: message)
    }

    public func deleteFilter(id: String, serverID: String) throws {
        throw SavedLogFilterStoreError.storageUnavailable(message: message)
    }
}

/// Deterministic in-memory repository strictly for unit tests and SwiftUI previews (never used as
/// a runtime fallback for persistent storage failures).
@MainActor
public final class InMemorySavedLogFilterStore: SavedLogFilterStoring {
    private var records: [SavedLogFilterRecord]
    public var forcedError: (any Error)?

    public init(initialRecords: [SavedLogFilterRecord] = [], forcedError: (any Error)? = nil) {
        self.records = initialRecords
        self.forcedError = forcedError
    }

    public func fetchFilters(forServerID serverID: String) throws -> [SavedLogFilterRecord] {
        if let forcedError {
            throw forcedError
        }
        let trimmed = serverID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed == serverID else {
            throw SavedLogFilterStoreError.invalidServerID
        }
        return
            records
            .filter { $0.serverID == serverID }
            .sorted { lhs, rhs in
                if lhs.updatedAt != rhs.updatedAt {
                    return lhs.updatedAt > rhs.updatedAt
                }
                if lhs.createdAt != rhs.createdAt {
                    return lhs.createdAt > rhs.createdAt
                }
                return lhs.id < rhs.id
            }
    }

    @discardableResult
    public func saveFilter(
        title: String,
        snapshot: SavedLogFilterSnapshot,
        serverID: String,
        id: String = UUID().uuidString,
        now: Date = Date()
    ) throws -> SavedLogFilterRecord {
        if let forcedError {
            throw forcedError
        }
        let trimmedServer = serverID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedServer.isEmpty, trimmedServer == serverID else {
            throw SavedLogFilterStoreError.invalidServerID
        }
        let trimmedID = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedID.isEmpty, trimmedID == id else {
            throw SavedLogFilterStoreError.invalidRecordID
        }
        _ = try snapshot.encodeCanonicalJSON()

        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTitle = trimmedTitle.isEmpty ? snapshot.defaultTitle : trimmedTitle
        let existingCreatedAt =
            records.first(where: { $0.id == id && $0.serverID == serverID })?.createdAt ?? now
        let updated = SavedLogFilterRecord(
            id: id,
            serverID: serverID,
            title: resolvedTitle,
            snapshot: snapshot,
            createdAt: existingCreatedAt,
            updatedAt: now
        )
        records.removeAll { $0.id == id && $0.serverID == serverID }
        records.append(updated)
        return updated
    }

    @discardableResult
    public func renameFilter(
        id: String,
        serverID: String,
        title: String,
        now: Date = Date()
    ) throws -> SavedLogFilterRecord {
        if let forcedError {
            throw forcedError
        }
        guard let index = records.firstIndex(where: { $0.id == id && $0.serverID == serverID }) else {
            throw SavedLogFilterStoreError.recordNotFound(id: id)
        }
        let existing = records[index]
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let fallback = existing.snapshot?.defaultTitle ?? existing.title
        let resolvedTitle = trimmedTitle.isEmpty ? fallback : trimmedTitle
        let updated = SavedLogFilterRecord(
            id: existing.id,
            serverID: existing.serverID,
            title: resolvedTitle,
            schemaVersion: existing.schemaVersion,
            payloadState: existing.payloadState,
            createdAt: existing.createdAt,
            updatedAt: now
        )
        records[index] = updated
        return updated
    }

    public func deleteFilter(id: String, serverID: String) throws {
        if let forcedError {
            throw forcedError
        }
        records.removeAll { $0.id == id && $0.serverID == serverID }
    }
}
