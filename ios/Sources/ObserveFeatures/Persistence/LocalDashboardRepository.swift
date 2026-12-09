// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Value-type snapshot of a persisted ``LocalDashboard`` record safe to pass across UI states and tests.
///
/// Carries raw canonical JSON bytes verbatim without decoding or substituting defaults so corrupted
/// records remain visible and recoverable in the catalog.
public struct LocalDashboardRecord: Sendable, Hashable, Identifiable {
    public var id: String {
        stableID
    }

    public let stableID: String
    public let serverProfileID: String
    public let dashboardName: String
    public let title: String
    public let rawJSON: Data
    public let createdAt: Date
    public let updatedAt: Date
    public let isBuiltInOverride: Bool

    public init(
        stableID: String,
        serverProfileID: String,
        dashboardName: String,
        title: String,
        rawJSON: Data,
        createdAt: Date,
        updatedAt: Date,
        isBuiltInOverride: Bool = false
    ) {
        self.stableID = stableID
        self.serverProfileID = serverProfileID
        self.dashboardName = dashboardName
        self.title = title
        self.rawJSON = rawJSON
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.isBuiltInOverride = isBuiltInOverride
    }
}

/// Typed errors thrown by ``LocalDashboardRepository`` operations.
public enum LocalDashboardRepositoryError: Error, Sendable, Hashable, LocalizedError {
    case invalidServerProfileID
    case invalidStableID
    case invalidBuiltInOverride(stableID: String, documentDashboard: String?)
    case cannotDeleteBuiltIn(stableID: String)
    case storageUnavailable(message: String)

    public var errorDescription: String? {
        switch self {
        case .invalidServerProfileID:
            return "Local dashboard server profile ID must be a non-empty identifier."
        case .invalidStableID:
            return "Local dashboard stable ID must be a non-empty identifier."
        case .invalidBuiltInOverride(let stableID, let documentDashboard):
            if let documentDashboard {
                return
                    "Invalid built-in override for '\(stableID)': "
                    + "document dashboard '\(documentDashboard)' must match the built-in identity."
            }
            return "Unrecognized built-in dashboard identifier '\(stableID)'."
        case .cannotDeleteBuiltIn(let stableID):
            return "Built-in dashboard '\(stableID)' cannot be deleted; reset its local override instead."
        case .storageUnavailable(let message):
            return "Local dashboard storage unavailable: \(message)"
        }
    }
}

/// Injectable persistence contract for device-local dashboards and built-in overrides scoped by
/// enrolled `serverProfileID`.
@MainActor
public protocol LocalDashboardRepository: AnyObject {
    /// Returns all persisted local boards and built-in overrides for `serverProfileID`.
    ///
    /// Never decodes, mutates, or drops rows with corrupted JSON bytes.
    func fetchDashboards(forServerProfileID serverProfileID: String) throws -> [LocalDashboardRecord]

    /// Fetches a single local record by composite identity `(serverProfileID, stableID, isBuiltInOverride)`.
    func fetchDashboard(
        serverProfileID: String,
        stableID: String,
        isBuiltInOverride: Bool
    ) throws -> LocalDashboardRecord?

    /// Atomically validates, canonicalizes, and upserts a local dashboard record for `(serverProfileID, stableID)`.
    ///
    /// Validation decodes `rawJSON` through ObserveKit's ``DashboardDecoder`` before mutating storage;
    /// if validation or persistence fails, any previously stored record remains unchanged.
    @discardableResult
    func upsertDashboard(
        serverProfileID: String,
        stableID: String,
        rawJSON: Data,
        isBuiltInOverride: Bool,
        now: Date
    ) throws -> LocalDashboardRecord

    /// Deletes an ordinary local dashboard (`isBuiltInOverride == false`) for `(serverProfileID, stableID)`.
    ///
    /// Built-in boards cannot be deleted via this method and throw
    /// ``LocalDashboardRepositoryError/cannotDeleteBuiltIn(stableID:)``.
    func deleteDashboard(serverProfileID: String, stableID: String) throws

    /// Idempotently deletes only the device-local override for `builtInID` under `serverProfileID`,
    /// leaving ordinary local boards (even one sharing the same dashboard name) untouched.
    ///
    /// - Returns: `true` if an existing override was removed, or `false` if none was stored.
    @discardableResult
    func resetBuiltInOverride(serverProfileID: String, builtInID: String) throws -> Bool

    /// Deletes all local boards and built-in overrides owned by `serverProfileID`.
    func deleteAllDashboards(forServerProfileID serverProfileID: String) throws
}

extension LocalDashboardRepository {
    /// Validates and atomically upserts a decoded ``DashboardDocument`` using its canonical raw JSON.
    @discardableResult
    public func upsertDashboard(
        serverProfileID: String,
        stableID: String,
        document: DashboardDocument,
        isBuiltInOverride: Bool = false,
        now: Date = Date()
    ) throws -> LocalDashboardRecord {
        try upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: stableID,
            rawJSON: document.rawJSON,
            isBuiltInOverride: isBuiltInOverride,
            now: now
        )
    }

    /// Validates and atomically upserts the local override for a built-in dashboard.
    @discardableResult
    public func upsertBuiltInOverride(
        serverProfileID: String,
        builtInID: String = BuiltInDashboards.onCallID,
        rawJSON: Data,
        now: Date = Date()
    ) throws -> LocalDashboardRecord {
        try upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: builtInID,
            rawJSON: rawJSON,
            isBuiltInOverride: true,
            now: now
        )
    }

    /// Validates and atomically upserts the local override for a built-in dashboard from a ``DashboardDocument``.
    @discardableResult
    public func upsertBuiltInOverride(
        serverProfileID: String,
        builtInID: String = BuiltInDashboards.onCallID,
        document: DashboardDocument,
        now: Date = Date()
    ) throws -> LocalDashboardRecord {
        try upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: builtInID,
            rawJSON: document.rawJSON,
            isBuiltInOverride: true,
            now: now
        )
    }

    /// Idempotently removes any local override for the built-in *On call* dashboard.
    @discardableResult
    public func resetOnCallOverride(forServerProfileID serverProfileID: String) throws -> Bool {
        try resetBuiltInOverride(
            serverProfileID: serverProfileID,
            builtInID: BuiltInDashboards.onCallID
        )
    }
}

/// Shared fail-closed validation applied before any local dashboard upsert mutates storage.
internal enum LocalDashboardValidation {
    internal struct ValidatedUpsert {
        let serverProfileID: String
        let stableID: String
        let dashboardName: String
        let title: String
        let canonicalRawJSON: Data
        let isBuiltInOverride: Bool
    }

    internal static func requireIdentifier(
        _ value: String,
        error: LocalDashboardRepositoryError
    ) throws -> String {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, value == trimmed else {
            throw error
        }
        return trimmed
    }

    internal static func validateUpsert(
        serverProfileID: String,
        stableID: String,
        rawJSON: Data,
        isBuiltInOverride: Bool
    ) throws -> ValidatedUpsert {
        let validProfileID = try requireIdentifier(
            serverProfileID,
            error: .invalidServerProfileID
        )
        let validStableID = try requireIdentifier(
            stableID,
            error: .invalidStableID
        )

        if isBuiltInOverride, !BuiltInDashboards.isBuiltIn(validStableID) {
            throw LocalDashboardRepositoryError.invalidBuiltInOverride(
                stableID: validStableID,
                documentDashboard: nil
            )
        }

        let decoded = try DashboardDecoder.decodeDocument(from: rawJSON)

        if isBuiltInOverride, decoded.dashboard != validStableID {
            throw LocalDashboardRepositoryError.invalidBuiltInOverride(
                stableID: validStableID,
                documentDashboard: decoded.dashboard
            )
        }

        return ValidatedUpsert(
            serverProfileID: validProfileID,
            stableID: validStableID,
            dashboardName: decoded.dashboard,
            title: decoded.title,
            canonicalRawJSON: decoded.rawJSON,
            isBuiltInOverride: isBuiltInOverride
        )
    }
}
