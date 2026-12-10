// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import Testing

private final class TestClockBox: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ initial: Date) {
        self.current = initial
    }

    func now() -> Date {
        lock.withLock { current }
    }

    func set(_ value: Date) {
        lock.withLock { current = value }
    }
}

@Suite("SavedLogFilter Snapshot, CRUD, and Recall")
@MainActor
struct SavedLogFilterPersistenceTests {
    nonisolated fileprivate static let baseTime = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Canonical snapshot encoding is sorted, deterministic, and excludes trace/issue/transient state")
    func canonicalSnapshotDeterministicAndBounded() throws {
        let filterA = LogFilterState(
            timeRange: .last6Hours,
            queryText: "  timeout  ",
            selectedLevels: [.error, .warn],
            predicates: [
                .isNot(.attribute("zone"), "us-east"),
                .matches(.promoted(.service), "uzir-*"),
                .equals(.attribute("path"), #"a*b?c\d"#),
                .exists(.promoted(.release)),
            ],
            traceID: "4b249cf4dce705a954ec4af56d2cf106",
            issueGroupID: "grp_incident_1"
        )
        let filterB = LogFilterState(
            timeRange: .last6Hours,
            queryText: "timeout",
            selectedLevels: [.warn, .error],
            predicates: [
                .exists(.promoted(.release)),
                .equals(.attribute("path"), #"a*b?c\d"#),
                .matches(.promoted(.service), "uzir-*"),
                .isNot(.attribute("zone"), "us-east"),
            ],
            traceID: nil,
            issueGroupID: nil
        )

        let snapA = filterA.toSavedSnapshot()
        let snapB = filterB.toSavedSnapshot()
        #expect(snapA == snapB)
        #expect(try snapA.encodeCanonicalJSON() == snapB.encodeCanonicalJSON())
        #expect(!snapA.predicates.contains(where: { $0.field == .promoted(.traceID) }))

        let restored = LogFilterState(savedSnapshot: snapA)
        #expect(restored.traceID == nil)
        #expect(restored.issueGroupID == nil)
        #expect(restored.queryText == "timeout")
        #expect(restored.sortedLevels == [.warn, .error])
        #expect(restored.timeRange == .last6Hours)
        #expect(restored.canonicalPredicates == snapA.predicates)

        // Duplicate fields in a directly constructed snapshot must fail closed on validation/encoding.
        let duplicateSnapshot = SavedLogFilterSnapshot(predicates: [
            .equals(.promoted(.service), "api"),
            .isNot(.promoted(.service), "staging"),
        ])
        #expect(throws: SavedLogFilterStoreError.self) {
            _ = try duplicateSnapshot.encodeCanonicalJSON()
        }
    }

    @Test("Saves with default title, renames preserving createdAt, isolates per server, and deletes idempotently")
    func saveRenameIsolateAndDelete() throws {
        let container = try SavedLogFilterContainerFactory.makeContainer(inMemory: true)
        let savedStore = SwiftDataSavedLogFilterStore(modelContainer: container)
        let clock = TestClockBox(Self.baseTime)

        let store = LogTailStore(
            logService: FakeLogService(),
            initialFilter: LogFilterState(
                timeRange: .last1Hour,
                queryText: "deadlock",
                selectedLevels: [.error],
                predicates: [.matches(.promoted(.service), "uzir-*")]
            ),
            isScoped: false,
            serverID: "server-prod",
            savedFilterStore: savedStore,
            now: { clock.now() }
        )
        defer { store.stop() }

        let saved = try #require(store.saveCurrentFilter(title: "   "))
        #expect(!saved.title.isEmpty)
        #expect(saved.createdAt == Self.baseTime)

        let laterTime = Self.baseTime.addingTimeInterval(120)
        clock.set(laterTime)
        let renamed = try #require(store.renameSavedFilter(id: saved.id, title: "  Uzir Deadlocks  "))
        #expect(renamed.title == "Uzir Deadlocks")
        #expect(renamed.createdAt == Self.baseTime)
        #expect(renamed.updatedAt == laterTime)
        #expect(renamed.snapshot == saved.snapshot)

        try savedStore.saveFilter(
            title: "Staging Only",
            snapshot: SavedLogFilterSnapshot(queryText: "staging-ping", timeRange: .last15Minutes),
            serverID: "server-staging",
            id: saved.id,
            now: laterTime
        )
        store.switchServer(serverID: "server-staging")
        #expect(store.savedFilters.map(\.title) == ["Staging Only"])
        #expect(store.recallSavedFilter(renamed) == false)

        store.switchServer(serverID: "server-prod")
        store.deleteSavedFilter(id: saved.id)
        store.deleteSavedFilter(id: saved.id)
        #expect(store.savedFilters.isEmpty)
        #expect(try savedStore.fetchFilters(forServerID: "server-staging").count == 1)
    }

    @Test("Recall replaces filter state whole-sale, clears transient UI state, and reloads exactly once")
    func recallReplacesWholeStateAndReloadsOnce() async throws {
        let container = try SavedLogFilterContainerFactory.makeContainer(inMemory: true)
        let savedStore = SwiftDataSavedLogFilterStore(modelContainer: container)
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let firstTail = fakeLogs.enqueueTailChannel()
        let recallTail = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .last1Hour,
                queryText: "deadlock",
                selectedLevels: [.error],
                predicates: [
                    .matches(.promoted(.service), "uzir-*"),
                    .equals(.attribute("literal"), "a*b?c"),
                ],
                traceID: "should-not-persist",
                issueGroupID: "grp_should_not_persist"
            ),
            isScoped: false,
            serverID: "server-prod",
            savedFilterStore: savedStore,
            now: { Self.baseTime }
        )
        defer { store.stop() }

        let saved = try #require(store.saveCurrentFilter(title: "Uzir Deadlocks"))
        store.applyFilterDraft(LogFilterState(timeRange: .last15Minutes, queryText: "other"))
        await firstTail.waitUntilConnected()
        store.pause()
        store.setScrolledAwayFromLive(true)
        store.toggleExpanded(recordID: "row-1")
        let callsBeforeRecall = fakeLogs.fetchLogsCallCount
        let tailsBeforeRecall = fakeLogs.tailLogsCallCount

        #expect(store.recallSavedFilter(saved) == true)
        await recallTail.waitUntilConnected()

        #expect(fakeLogs.fetchLogsCallCount == callsBeforeRecall + 1)
        #expect(fakeLogs.tailLogsCallCount == tailsBeforeRecall + 1)
        #expect(store.isPaused == false)
        #expect(store.isScrolledAwayFromLive == false)
        #expect(store.expandedRecordIDs.isEmpty)
        #expect(store.filter.queryText == "deadlock")
        #expect(store.filter.traceID == nil)
        #expect(store.filter.issueGroupID == nil)
        #expect(
            store.filter.canonicalPredicates == [
                .matches(.promoted(.service), "uzir-*"),
                .equals(.attribute("literal"), "a*b?c"),
            ]
        )
    }
}

@Suite("SavedLogFilter Disk Relaunch and Fail-Closed Guards")
@MainActor
struct SavedLogFilterFailClosedTests {
    @Test("Persists saved log filters across disk SQLite ModelContainer relaunch")
    func persistsAcrossDiskContainerRelaunch() throws {
        let baseTime = SavedLogFilterPersistenceTests.baseTime
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("observe-saved-log-filter-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer {
            try? FileManager.default.removeItem(at: tempDir)
        }

        let storeURL = tempDir.appendingPathComponent("saved-log-filters.store")
        let snapshot = SavedLogFilterSnapshot(
            queryText: "connection refused",
            levels: [.error, .fatal],
            timeRange: .absolute(
                from: baseTime.addingTimeInterval(-3_600),
                to: baseTime.addingTimeInterval(-1_800)
            ),
            predicates: [
                .matches(.promoted(.service), "uzir-*"),
                .isNot(.promoted(.environment), "dev"),
                .exists(.attribute("region")),
                .equals(.attribute("esc"), #"a\*b\?c\\d"#),
            ]
        )

        do {
            let firstContainer = try SavedLogFilterContainerFactory.makeContainer(url: storeURL)
            let firstStore = SwiftDataSavedLogFilterStore(modelContainer: firstContainer)
            try firstStore.saveFilter(
                title: "Incident Window",
                snapshot: snapshot,
                serverID: "srv-1",
                id: "flt-1",
                now: baseTime
            )
        }

        let reopenedContainer = try SavedLogFilterContainerFactory.makeContainer(url: storeURL)
        let reopenedStore = SwiftDataSavedLogFilterStore(modelContainer: reopenedContainer)
        let fetched = try reopenedStore.fetchFilters(forServerID: "srv-1")

        #expect(fetched.count == 1)
        let record = try #require(fetched.first)
        #expect(record.id == "flt-1")
        #expect(record.title == "Incident Window")
        #expect(record.snapshot == snapshot)
    }

    @Test("Corrupted and unsupported schema payloads are excluded from recall but preserved for deletion")
    func corruptAndUnsupportedPayloadsFailClosedAndRemainDeletable() throws {
        let baseTime = SavedLogFilterPersistenceTests.baseTime
        let container = try SavedLogFilterContainerFactory.makeContainer(inMemory: true)
        let context = ModelContext(container)

        context.insert(
            SavedLogFilter(
                id: "future-v99",
                serverID: "srv-1",
                title: "Future Version",
                schemaVersion: 99,
                payloadData: Data(#"{"schema_version":99}"#.utf8),
                createdAt: baseTime,
                updatedAt: baseTime
            )
        )
        context.insert(
            SavedLogFilter(
                id: "corrupt-json",
                serverID: "srv-1",
                title: "Damaged Record",
                schemaVersion: 1,
                payloadData: Data("{broken-json".utf8),
                createdAt: baseTime,
                updatedAt: baseTime
            )
        )
        try context.save()

        let fakeLogs = FakeLogService()
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(queryText: "keep-me"),
            isScoped: false,
            serverID: "srv-1",
            savedFilterStore: SwiftDataSavedLogFilterStore(modelContainer: container),
            now: { baseTime }
        )
        defer { store.stop() }

        #expect(store.savedFilters.isEmpty)
        #expect(store.unreadableSavedFilters.count == 2)
        for unreadable in store.unreadableSavedFilters {
            #expect(unreadable.payloadState.failureDescription != nil)
            #expect(store.recallSavedFilter(unreadable) == false)
            #expect(store.filter.queryText == "keep-me")
            #expect(fakeLogs.fetchLogsCallCount == 0)
        }

        store.deleteSavedFilter(id: "future-v99")
        store.deleteSavedFilter(id: "corrupt-json")
        #expect(store.unreadableSavedFilters.isEmpty)
    }

    @Test("Persistence failure is visible, disables saving, and never falls back silently to memory")
    func persistenceFailureFailsClosed() {
        let failingStore = FailingSavedLogFilterStore(message: "Disk full")
        let store = LogTailStore(
            logService: FakeLogService(),
            initialFilter: LogFilterState(queryText: "important"),
            isScoped: false,
            serverID: "srv-1",
            savedFilterStore: failingStore,
            now: { SavedLogFilterPersistenceTests.baseTime }
        )
        defer { store.stop() }

        #expect(store.savedFiltersPersistenceError?.contains("Disk full") == true)
        #expect(store.canSaveFilters == false)
        #expect(store.saveCurrentFilter(title: "Should Fail") == nil)
        #expect(store.savedFilterStatusMessage == nil)
        #expect(store.filter.queryText == "important")
    }

    @Test("Scoped drill-down Logs store prohibits saving and recalling filters")
    func scopedLogsProhibitsSaveAndRecall() {
        let fakeLogs = FakeLogService()
        let scope = LogScope(
            timeRange: .last15Minutes,
            service: "checkout-api",
            traceID: "trace-123"
        )
        let scopedStore = LogTailStore(logService: fakeLogs, scope: scope)
        defer { scopedStore.stop() }

        #expect(scopedStore.isScoped == true)
        #expect(scopedStore.canSaveFilters == false)
        #expect(scopedStore.saveCurrentFilter(title: "Blocked") == nil)

        let foreignRecord = SavedLogFilterRecord(
            id: "r1",
            serverID: "srv-1",
            title: "Root Filter",
            snapshot: SavedLogFilterSnapshot(queryText: "root"),
            createdAt: SavedLogFilterPersistenceTests.baseTime,
            updatedAt: SavedLogFilterPersistenceTests.baseTime
        )
        #expect(scopedStore.recallSavedFilter(foreignRecord) == false)
        #expect(scopedStore.filter.service == "checkout-api")
        #expect(scopedStore.filter.traceID == "trace-123")
        #expect(fakeLogs.fetchLogsCallCount == 0)
    }
}
