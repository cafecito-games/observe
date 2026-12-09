// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// In-memory ``LocalDashboardRepository`` implementation for unit tests and SwiftUI previews.
///
/// Mirrors ``SwiftDataLocalDashboardRepository`` validation, profile isolation, composite uniqueness,
/// non-deletable built-ins, and idempotent reset semantics. Never used as a silent runtime fallback.
@MainActor
public final class InMemoryLocalDashboardRepository: LocalDashboardRepository {
    private var recordsByCompositeKey: [String: LocalDashboardRecord] = [:]

    public init(initialRecords: [LocalDashboardRecord] = []) {
        for record in initialRecords {
            let key = LocalDashboard.makeCompositeKey(
                serverProfileID: record.serverProfileID,
                stableID: record.stableID,
                isBuiltInOverride: record.isBuiltInOverride
            )
            recordsByCompositeKey[key] = record
        }
    }

    public func fetchDashboards(forServerProfileID serverProfileID: String) throws -> [LocalDashboardRecord] {
        let targetProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        return recordsByCompositeKey.values
            .filter { $0.serverProfileID == targetProfileID }
            .sorted { lhs, rhs in
                if lhs.createdAt != rhs.createdAt {
                    return lhs.createdAt < rhs.createdAt
                }
                return lhs.stableID < rhs.stableID
            }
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
        let key = LocalDashboard.makeCompositeKey(
            serverProfileID: validProfileID,
            stableID: validStableID,
            isBuiltInOverride: isBuiltInOverride
        )
        return recordsByCompositeKey[key]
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
        let key = LocalDashboard.makeCompositeKey(
            serverProfileID: validated.serverProfileID,
            stableID: validated.stableID,
            isBuiltInOverride: validated.isBuiltInOverride
        )
        let existingCreatedAt = recordsByCompositeKey[key]?.createdAt ?? now
        let updated = LocalDashboardRecord(
            stableID: validated.stableID,
            serverProfileID: validated.serverProfileID,
            dashboardName: validated.dashboardName,
            title: validated.title,
            rawJSON: validated.canonicalRawJSON,
            createdAt: existingCreatedAt,
            updatedAt: now,
            isBuiltInOverride: validated.isBuiltInOverride
        )
        recordsByCompositeKey[key] = updated
        return updated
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
        if recordsByCompositeKey.removeValue(forKey: localKey) != nil {
            return
        }
        if BuiltInDashboards.isBuiltIn(validStableID) {
            throw LocalDashboardRepositoryError.cannotDeleteBuiltIn(stableID: validStableID)
        }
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
        return recordsByCompositeKey.removeValue(forKey: overrideKey) != nil
    }

    public func deleteAllDashboards(forServerProfileID serverProfileID: String) throws {
        let targetProfileID = try LocalDashboardValidation.requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        recordsByCompositeKey = recordsByCompositeKey.filter { _, record in
            record.serverProfileID != targetProfileID
        }
    }
}
