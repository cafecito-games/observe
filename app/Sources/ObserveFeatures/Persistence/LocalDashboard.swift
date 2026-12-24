// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftData

/// Persisted SwiftData record representing a device-local dashboard document or built-in override
/// scoped to an enrolled server profile ID.
///
/// Stored in its own dedicated on-device SwiftData store (`ObserveLocalDashboards`) with CloudKit
/// explicitly disabled so local boards stay isolated from ``ServerProfile`` persistence and never
/// sync off-device.
@Model
public final class LocalDashboard {
    /// Collision-free composite uniqueness key scoping a record by `(isBuiltInOverride, serverProfileID, stableID)`.
    @Attribute(.unique) public var compositeKey: String
    /// Stable local identifier (UUID for ordinary local boards, or built-in ID such as `"on-call"` for overrides).
    public var stableID: String
    /// Enrolled server profile identifier that owns this local record.
    public var serverProfileID: String
    /// Storage dashboard name (`document.dashboard`) cached alongside the raw JSON for corrupt-row fallback.
    public var dashboardName: String
    /// Human-readable dashboard title (`document.title`) cached alongside the raw JSON for corrupt-row fallback.
    public var title: String
    /// Complete canonical JSON bytes of the dashboard document, persisted losslessly without a second schema.
    public var rawJSON: Data
    public var createdAt: Date
    public var updatedAt: Date
    /// `true` when this row stores the device-local override for a synthesized built-in board.
    public var isBuiltInOverride: Bool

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
        self.compositeKey = Self.makeCompositeKey(
            serverProfileID: serverProfileID,
            stableID: stableID,
            isBuiltInOverride: isBuiltInOverride
        )
        self.stableID = stableID
        self.serverProfileID = serverProfileID
        self.dashboardName = dashboardName
        self.title = title
        self.rawJSON = rawJSON
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.isBuiltInOverride = isBuiltInOverride
    }

    /// Collision-free composite uniqueness key isolating ordinary local boards and built-in overrides
    /// per enrolled server profile.
    public static func makeCompositeKey(
        serverProfileID: String,
        stableID: String,
        isBuiltInOverride: Bool
    ) -> String {
        let kindPrefix = isBuiltInOverride ? "builtin" : "local"
        return "\(kindPrefix):\(serverProfileID.utf8.count):\(serverProfileID):\(stableID)"
    }
}

/// Dedicated on-device SwiftData schema and `ModelContainer` factory for ``LocalDashboard`` persistence.
///
/// Always configures `cloudKitDatabase: .none` and fails closed when the store cannot be opened;
/// callers must never substitute an ephemeral in-memory store on persistent store failure.
public enum LocalDashboardContainerFactory: Sendable {
    /// Dedicated SwiftData store name isolated from ``ServerProfile``.
    public static let storeName = "ObserveLocalDashboards"

    public static var schema: Schema {
        Schema([LocalDashboard.self])
    }

    @MainActor
    private static var cachedPersistentContainer: ModelContainer?

    /// Builds a dedicated local-only `ModelConfiguration` with CloudKit explicitly disabled.
    public static func makeConfiguration(inMemory: Bool = false) -> ModelConfiguration {
        ModelConfiguration(
            storeName,
            schema: schema,
            isStoredInMemoryOnly: inMemory,
            cloudKitDatabase: .none
        )
    }

    /// Builds a file-backed local-only `ModelConfiguration` at an explicit SQLite store URL with
    /// CloudKit explicitly disabled.
    public static func makeConfiguration(url: URL) -> ModelConfiguration {
        ModelConfiguration(
            storeName,
            schema: schema,
            url: url,
            cloudKitDatabase: .none
        )
    }

    /// Creates a SwiftData `ModelContainer` for ``LocalDashboard``.
    ///
    /// Pass `inMemory: true` only in unit tests and SwiftUI previews.
    public static func makeContainer(inMemory: Bool = false) throws -> ModelContainer {
        let configuration = makeConfiguration(inMemory: inMemory)
        return try ModelContainer(for: schema, configurations: [configuration])
    }

    /// Creates a file-backed SwiftData `ModelContainer` at an explicit SQLite store URL.
    public static func makeContainer(url: URL) throws -> ModelContainer {
        let configuration = makeConfiguration(url: url)
        return try ModelContainer(for: schema, configurations: [configuration])
    }

    /// Returns a process-shared durable `ModelContainer` for runtime local dashboards.
    ///
    /// Fails closed by throwing if the durable store cannot be opened.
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
