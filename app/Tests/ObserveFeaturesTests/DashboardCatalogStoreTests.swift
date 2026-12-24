// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import Testing

@Suite("DashboardCatalogStore Built-in, Ordering & Failure Isolation")
struct DashboardCatalogStoreTests {
    private typealias Fixtures = DashboardCatalogTestFixtures

    @Test("Canonical shipped On call fixture satisfies version-1 schema contract")
    func shippedOnCallFixtureMatchesContract() throws {
        let document = try BuiltInDashboards.decodeOnCall()
        #expect(document.version == 1)
        #expect(document.dashboard == "on-call")
        #expect(document.title == "On call")
        #expect(document.range == "1h")
        #expect(document.refresh == "15s")
        #expect(document.widgetCount == 2)

        let glance = try #require(document.glance)
        #expect(glance.sections == ["overview", "active-alerts"])
        #expect(glance.alertTakeover == .critical)

        #expect(document.sections.count == 2)
        #expect(document.sections[0].id == "overview")
        #expect(document.sections[0].rows[0].widgets[0].kind == .known(.alertStatus))

        #expect(document.sections[1].id == "active-alerts")
        #expect(document.sections[1].rows[0].widgets[0].kind == .known(.alertList))
        #expect(document.sections[1].rows[0].widgets[0].states == [.firing, .pending])

        let reparsed = try DashboardDecoder.decodeDocument(from: document.rawJSON)
        #expect(reparsed == document)
    }

    @Test("Corrupt shipped On call fixture surfaces unavailable built-in entry at runtime without crashing")
    @MainActor
    func corruptShippedOnCallFixtureFailsClosed() async throws {
        let repository = InMemoryLocalDashboardRepository()
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-1",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "checkout", title: "Checkout"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )

        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: FakeDashboardService(listResponse: .success([])),
            localRepository: repository,
            builtInOnCallFixture: { Data("{corrupt-on-call".utf8) }
        )
        await store.load()

        let onCall = try #require(store.builtInOnCallEntry)
        #expect(onCall.id == .builtInOnCall)
        #expect(onCall.badgeText == "BUILT-IN")
        #expect(onCall.documentState.isFailed)
        #expect(onCall.lastGoodDocument == nil)

        let local = try #require(store.entry(for: DashboardCatalogID(source: .local, stableID: "local-1")))
        #expect(local.documentState.isLoaded)
    }

    @Test("Merges built-in, local, and published boards with distinct composite IDs, badges, and deterministic order")
    @MainActor
    func mergesSourcesWithCompositeIdentityAndDeterministicOrder() async throws {
        let store = try makeCollisionAndOrderingStore()
        await store.load()

        #expect(store.catalogState.isLoaded)
        let expectedIDs: [DashboardCatalogID] = [
            DashboardCatalogID(source: .builtIn, stableID: "on-call"),
            DashboardCatalogID(source: .local, stableID: "local-a"),
            DashboardCatalogID(source: .local, stableID: "local-on-call"),
            DashboardCatalogID(source: .local, stableID: "local-z"),
            DashboardCatalogID(source: .published, stableID: "checkout"),
            DashboardCatalogID(source: .published, stableID: "infra"),
            DashboardCatalogID(source: .published, stableID: "on-call"),
        ]
        #expect(store.entries.map(\.id) == expectedIDs)
        #expect(store.entries.map(\.badgeText) == ["BUILT-IN", "LOCAL", "LOCAL", "LOCAL", "PUB", "PUB", "PUB"])

        let builtIn = try #require(store.entry(for: DashboardCatalogID(source: .builtIn, stableID: "on-call")))
        let localOnCall = try #require(
            store.entry(for: DashboardCatalogID(source: .local, stableID: "local-on-call"))
        )
        let pubOnCall = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "on-call"))
        )
        #expect(builtIn.isDeletable == false)
        #expect(builtIn.documentState.value?.widgetCount == 2)
        #expect(localOnCall.isDeletable == true)
        #expect(localOnCall.documentState.value?.widgetCount == 1)
        #expect(pubOnCall.isDeletable == true)
        #expect(pubOnCall.revision == 3)
    }

    @Test("On call override keeps built-in identity and reset reveals shipped definition idempotently")
    @MainActor
    func builtInOverrideAndResetLifecycle() async throws {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let repository = SwiftDataLocalDashboardRepository(modelContainer: container)
        let pubOnCall = try Fixtures.makePublishedRecord(name: "on-call", title: "Server On Call", revision: 1)
        let service = FakeDashboardService(
            listResponse: .success([Fixtures.makeSummary(name: "on-call", title: "Server On Call", revision: 1)]),
            recordResponse: .success(pubOnCall)
        )
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repository,
            now: { Fixtures.t1 }
        )

        try store.upsertLocalDashboard(
            stableID: "local-on-call",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "Ordinary Local On Call"),
            isBuiltInOverride: false
        )
        await store.loadIfNeeded()
        #expect(store.builtInOnCallEntry?.hasBuiltInOverride == false)

        try store.upsertLocalDashboard(
            stableID: BuiltInDashboards.onCallID,
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "On call (Custom)"),
            isBuiltInOverride: true
        )
        let overridden = try #require(store.builtInOnCallEntry)
        #expect(overridden.id == .builtInOnCall)
        #expect(overridden.badgeText == "BUILT-IN")
        #expect(overridden.hasBuiltInOverride == true)
        #expect(overridden.canResetBuiltInOverride == true)
        #expect(overridden.title == "On call (Custom)")

        #expect(throws: LocalDashboardRepositoryError.cannotDeleteBuiltIn(stableID: "on-call")) {
            try store.deleteLocalDashboard(id: .builtInOnCall)
        }

        #expect(try store.resetBuiltInOverride() == true)
        #expect(store.builtInOnCallEntry?.hasBuiltInOverride == false)
        #expect(store.builtInOnCallEntry?.title == "On call")
        #expect(store.entry(for: DashboardCatalogID(source: .local, stableID: "local-on-call")) != nil)
        #expect(store.entry(for: DashboardCatalogID(source: .published, stableID: "on-call")) != nil)
        #expect(try store.resetBuiltInOverride() == false)
    }

    @Test("Corrupt local row and corrupt built-in override stay visible and isolated without modifying bytes")
    @MainActor
    func corruptLocalAndBuiltInOverrideStayVisibleAndUntouched() async throws {
        let corruptLocalBytes = Data("not-valid-json".utf8)
        let corruptOverrideBytes = Data("{\"version\": 1, \"dashboard\": \"on-call\", \"sections\": \"bad\"}".utf8)
        let repository = try makeCorruptSeededRepository(
            corruptLocalBytes: corruptLocalBytes,
            corruptOverrideBytes: corruptOverrideBytes
        )
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: FakeDashboardService(listResponse: .success([])),
            localRepository: repository
        )
        await store.load()

        let builtIn = try #require(store.builtInOnCallEntry)
        #expect(builtIn.hasBuiltInOverride == true)
        #expect(builtIn.documentState.isFailed)
        #expect(builtIn.localRawJSON == corruptOverrideBytes)

        let corruptEntry = try #require(
            store.entry(for: DashboardCatalogID(source: .local, stableID: "corrupt-local"))
        )
        #expect(corruptEntry.badgeText == "LOCAL")
        #expect(corruptEntry.documentState.isFailed)
        #expect(corruptEntry.localRawJSON == corruptLocalBytes)
        #expect(
            store.entry(for: DashboardCatalogID(source: .local, stableID: "healthy-local"))?.documentState.isLoaded
                == true
        )

        let storedCorrupt = try #require(
            try repository.fetchDashboard(
                serverProfileID: "server-1",
                stableID: "corrupt-local",
                isBuiltInOverride: false
            )
        )
        #expect(storedCorrupt.rawJSON == corruptLocalBytes)

        #expect(try store.resetBuiltInOverride() == true)
        #expect(store.builtInOnCallEntry?.documentState.isLoaded == true)
    }

    @Test("Catalog surfaces storage failure when local SwiftData store cannot open without ephemeral fallback")
    @MainActor
    func localStoreOpenFailureFailsClosed() async throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("observe-catalog-open-fail-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let blockerFile = tempDir.appendingPathComponent("blocker")
        try Data("x".utf8).write(to: blockerFile)
        let impossibleURL = blockerFile.appendingPathComponent("dashboards.store")

        let service = FakeDashboardService(listResponse: .success([]))
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            openLocalRepository: { try SwiftDataLocalDashboardRepository.open(url: impossibleURL) }
        )

        #expect(store.catalogState.isFailed)
        #expect(store.localStorageError != nil)
        #expect(store.entries.isEmpty)

        await store.load()
        #expect(store.catalogState.isFailed)
        #expect(service.listDashboardsCallCount == 0)

        #expect(throws: (any Error).self) {
            try store.upsertLocalDashboard(
                stableID: "local-1",
                rawJSON: Fixtures.makeBoardJSON(dashboard: "test", title: "Test")
            )
        }
    }
}

extension DashboardCatalogStoreTests {
    @MainActor
    private func makeCollisionAndOrderingStore() throws -> DashboardCatalogStore {
        let repository = InMemoryLocalDashboardRepository()
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-z",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "zebra", title: "zebra local"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-on-call",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "On call"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-a",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "alpha", title: "Alpha Local"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )

        let pubOnCall = try Fixtures.makePublishedRecord(name: "on-call", title: "On call", revision: 3)
        let pubInfra = try Fixtures.makePublishedRecord(name: "infra", title: "infra", revision: 1)
        let pubCheckout = try Fixtures.makePublishedRecord(name: "checkout", title: "Checkout Health", revision: 2)

        let service = FakeDashboardService(
            listResponse: .success([
                Fixtures.makeSummary(name: "on-call", title: "On call", revision: 3),
                Fixtures.makeSummary(name: "infra", title: "infra", revision: 1),
                Fixtures.makeSummary(name: "checkout", title: "Checkout Health", revision: 2),
            ])
        )
        service.setRecordHandler { request in
            switch request.name {
            case "on-call": return pubOnCall
            case "infra": return pubInfra
            case "checkout": return pubCheckout
            default: throw ObserveError.notFound(message: request.name)
            }
        }
        return DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repository
        )
    }

    @MainActor
    private func makeCorruptSeededRepository(
        corruptLocalBytes: Data,
        corruptOverrideBytes: Data
    ) throws -> SwiftDataLocalDashboardRepository {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let context = ModelContext(container)
        context.insert(
            LocalDashboard(
                stableID: "corrupt-local",
                serverProfileID: "server-1",
                dashboardName: "broken-local",
                title: "Broken Local",
                rawJSON: corruptLocalBytes,
                createdAt: Fixtures.t0,
                updatedAt: Fixtures.t0,
                isBuiltInOverride: false
            )
        )
        context.insert(
            LocalDashboard(
                stableID: BuiltInDashboards.onCallID,
                serverProfileID: "server-1",
                dashboardName: BuiltInDashboards.onCallID,
                title: "Corrupt Override",
                rawJSON: corruptOverrideBytes,
                createdAt: Fixtures.t0,
                updatedAt: Fixtures.t0,
                isBuiltInOverride: true
            )
        )
        try context.save()

        let repository = SwiftDataLocalDashboardRepository(modelContainer: container)
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "healthy-local",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "healthy", title: "Healthy Local"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        return repository
    }
}
