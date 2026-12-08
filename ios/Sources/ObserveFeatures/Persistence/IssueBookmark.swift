// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftData

/// Persisted SwiftData record representing an issue bookmarked by the user for a specific server.
@Model
public final class IssueBookmark {
    @Attribute(.unique) public var compositeKey: String
    public var serverID: String
    public var groupID: String
    public var title: String
    public var bookmarkedAt: Date

    public init(
        serverID: String,
        groupID: String,
        title: String,
        bookmarkedAt: Date = Date()
    ) {
        self.compositeKey = Self.makeCompositeKey(serverID: serverID, groupID: groupID)
        self.serverID = serverID
        self.groupID = groupID
        self.title = title
        self.bookmarkedAt = bookmarkedAt
    }

    /// Collision-free composite key scoping a bookmark to both `serverID` and `groupID`.
    public static func makeCompositeKey(serverID: String, groupID: String) -> String {
        "\(serverID.utf8.count):\(serverID):\(groupID)"
    }
}

/// Dedicated SwiftData schema and container factory for ``IssueBookmark`` persistence so bookmarks
/// live in their own named store (`IssueBookmarks`) independent of server-profile storage.
public enum IssueBookmarkModelContainerFactory: Sendable {
    public static let storeName = "IssueBookmarks"

    public static var schema: Schema {
        Schema([IssueBookmark.self])
    }

    /// Creates a SwiftData `ModelContainer` for ``IssueBookmark`` records.
    ///
    /// Pass `inMemory: true` in unit tests and SwiftUI previews, or provide an explicit `url`
    /// when testing cross-launch disk persistence in an isolated temporary directory.
    public static func makeContainer(
        inMemory: Bool = false,
        url: URL? = nil
    ) throws -> ModelContainer {
        let configuration: ModelConfiguration
        if let url {
            configuration = ModelConfiguration(schema: schema, url: url)
        } else {
            configuration = ModelConfiguration(
                storeName,
                schema: schema,
                isStoredInMemoryOnly: inMemory
            )
        }
        return try ModelContainer(for: schema, configurations: [configuration])
    }

    @MainActor
    private static var cachedSharedContainer: ModelContainer?

    /// Lazily opens and caches the durable on-device `ModelContainer` for issue bookmarks.
    @MainActor
    public static func sharedPersistentContainer() throws -> ModelContainer {
        if let cachedSharedContainer {
            return cachedSharedContainer
        }
        let container = try makeContainer(inMemory: false)
        cachedSharedContainer = container
        return container
    }
}

/// Value-type snapshot of a persisted ``IssueBookmark`` safe to pass across UI and concurrency boundaries.
public struct IssueBookmarkSnapshot: Sendable, Hashable, Identifiable {
    public var id: String {
        IssueBookmark.makeCompositeKey(serverID: serverID, groupID: groupID)
    }

    public let serverID: String
    public let groupID: String
    public let title: String
    public let bookmarkedAt: Date

    public init(
        serverID: String,
        groupID: String,
        title: String,
        bookmarkedAt: Date
    ) {
        self.serverID = serverID
        self.groupID = groupID
        self.title = title
        self.bookmarkedAt = bookmarkedAt
    }
}

/// Persistence contract for issue bookmarks so stores can run against SwiftData in production and
/// in-memory SwiftData containers or test doubles in unit tests.
@MainActor
public protocol IssueBookmarkStoring: AnyObject {
    /// Returns `true` when `groupID` is bookmarked under `serverID`.
    func isBookmarked(serverID: String, groupID: String) throws -> Bool

    /// Inserts or updates a bookmark for `(serverID, groupID)` and returns its persisted snapshot.
    @discardableResult
    func bookmark(
        serverID: String,
        groupID: String,
        title: String,
        bookmarkedAt: Date
    ) throws -> IssueBookmarkSnapshot

    /// Removes any existing bookmark for `(serverID, groupID)`.
    func removeBookmark(serverID: String, groupID: String) throws

    /// Lists all bookmarks for `serverID`, ordered most-recently bookmarked first.
    func fetchBookmarks(serverID: String) throws -> [IssueBookmarkSnapshot]
}

/// `@MainActor` SwiftData repository backing issue bookmark persistence across app launches.
@MainActor
public final class SwiftDataIssueBookmarkStore: IssueBookmarkStoring {
    public let modelContainer: ModelContainer
    private let modelContext: ModelContext

    public init(modelContainer: ModelContainer) {
        self.modelContainer = modelContainer
        self.modelContext = ModelContext(modelContainer)
    }

    /// Creates a store bound to the shared persistent ``IssueBookmarkModelContainerFactory`` container.
    public static func makeSharedPersistent() throws -> SwiftDataIssueBookmarkStore {
        SwiftDataIssueBookmarkStore(
            modelContainer: try IssueBookmarkModelContainerFactory.sharedPersistentContainer()
        )
    }

    public func isBookmarked(serverID: String, groupID: String) throws -> Bool {
        try fetchModel(serverID: serverID, groupID: groupID) != nil
    }

    @discardableResult
    public func bookmark(
        serverID: String,
        groupID: String,
        title: String,
        bookmarkedAt: Date
    ) throws -> IssueBookmarkSnapshot {
        if let existing = try fetchModel(serverID: serverID, groupID: groupID) {
            existing.title = title
            existing.bookmarkedAt = bookmarkedAt
            try modelContext.save()
            return Self.snapshot(from: existing)
        }

        let created = IssueBookmark(
            serverID: serverID,
            groupID: groupID,
            title: title,
            bookmarkedAt: bookmarkedAt
        )
        modelContext.insert(created)
        try modelContext.save()
        return Self.snapshot(from: created)
    }

    public func removeBookmark(serverID: String, groupID: String) throws {
        let key = IssueBookmark.makeCompositeKey(serverID: serverID, groupID: groupID)
        let descriptor = FetchDescriptor<IssueBookmark>(
            predicate: #Predicate<IssueBookmark> { bookmark in
                bookmark.compositeKey == key
            }
        )
        let matches = try modelContext.fetch(descriptor)
        guard !matches.isEmpty else {
            return
        }
        for match in matches {
            modelContext.delete(match)
        }
        try modelContext.save()
    }

    public func fetchBookmarks(serverID: String) throws -> [IssueBookmarkSnapshot] {
        let targetServerID = serverID
        let descriptor = FetchDescriptor<IssueBookmark>(
            predicate: #Predicate<IssueBookmark> { bookmark in
                bookmark.serverID == targetServerID
            },
            sortBy: [SortDescriptor(\IssueBookmark.bookmarkedAt, order: .reverse)]
        )
        return try modelContext.fetch(descriptor).map(Self.snapshot(from:))
    }

    private func fetchModel(serverID: String, groupID: String) throws -> IssueBookmark? {
        let key = IssueBookmark.makeCompositeKey(serverID: serverID, groupID: groupID)
        var descriptor = FetchDescriptor<IssueBookmark>(
            predicate: #Predicate<IssueBookmark> { bookmark in
                bookmark.compositeKey == key
            }
        )
        descriptor.fetchLimit = 1
        return try modelContext.fetch(descriptor).first
    }

    private static func snapshot(from bookmark: IssueBookmark) -> IssueBookmarkSnapshot {
        IssueBookmarkSnapshot(
            serverID: bookmark.serverID,
            groupID: bookmark.groupID,
            title: bookmark.title,
            bookmarkedAt: bookmark.bookmarkedAt
        )
    }
}
