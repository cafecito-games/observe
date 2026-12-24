// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import SwiftData
import Testing

@Suite("LocalDashboard SwiftData Persistence & Repository")
struct LocalDashboardPersistenceTests {
    private typealias Fixtures = DashboardCatalogTestFixtures

    @Test("Dedicated store configuration disables CloudKit and uses isolated store name")
    func containerConfigurationDisablesCloudKit() {
        #expect(LocalDashboardContainerFactory.storeName == "ObserveLocalDashboards")

        let persistentConfig = LocalDashboardContainerFactory.makeConfiguration(inMemory: false)
        #expect(persistentConfig.name == "ObserveLocalDashboards")
        #expect(persistentConfig.isStoredInMemoryOnly == false)
        #expect(persistentConfig.cloudKitContainerIdentifier == nil)

        let url = FileManager.default.temporaryDirectory
            .appendingPathComponent("observe-local-config-check.store")
        let urlConfig = LocalDashboardContainerFactory.makeConfiguration(url: url)
        #expect(urlConfig.name == "ObserveLocalDashboards")
        #expect(urlConfig.url == url)
        #expect(urlConfig.cloudKitContainerIdentifier == nil)
    }

    @Test("Persists local boards across disk ModelContainer relaunch and isolates server profiles")
    @MainActor
    func persistsAcrossDiskRelaunchAndIsolatesProfiles() throws {
        let tempDir = try makeTempDirectory(prefix: "observe-local-dashboards")
        defer { try? FileManager.default.removeItem(at: tempDir) }
        let storeURL = tempDir.appendingPathComponent("local-dashboards.store")

        try seedTwoServersOnDisk(at: storeURL)

        let reopenedRepo = try SwiftDataLocalDashboardRepository.open(url: storeURL)
        let prodRecords = try reopenedRepo.fetchDashboards(forServerProfileID: "server-prod")
        let stagingRecords = try reopenedRepo.fetchDashboards(forServerProfileID: "server-staging")

        #expect(prodRecords.count == 1)
        #expect(stagingRecords.count == 1)

        let restoredProd = try #require(prodRecords.first)
        #expect(restoredProd.stableID == "local-1")
        #expect(restoredProd.dashboardName == "checkout-local")
        #expect(restoredProd.title == "Checkout Local")

        let decodedProd = try DashboardDecoder.decodeDocument(from: restoredProd.rawJSON)
        #expect(decodedProd.unknownFields["x_custom"] == .string("preserve-me"))

        let restoredStaging = try #require(stagingRecords.first)
        #expect(restoredStaging.serverProfileID == "server-staging")
        #expect(restoredStaging.dashboardName == "staging-local")
    }

    @Test("Atomic upsert preserves createdAt on update and leaves previous row untouched on invalid JSON")
    @MainActor
    func atomicUpsertPreservesPreviousRowOnFailure() throws {
        let swiftDataContainer = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let repositories: [any LocalDashboardRepository] = [
            SwiftDataLocalDashboardRepository(modelContainer: swiftDataContainer),
            InMemoryLocalDashboardRepository(),
        ]

        for repository in repositories {
            try assertAtomicUpsertBehavior(on: repository)
        }
    }

    @Test("Built-in override reset is idempotent and leaves ordinary local board named on-call untouched")
    @MainActor
    func builtInOverrideAndIdempotentReset() throws {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let repositories: [any LocalDashboardRepository] = [
            SwiftDataLocalDashboardRepository(modelContainer: container),
            InMemoryLocalDashboardRepository(),
        ]

        for repository in repositories {
            try assertBuiltInOverrideResetBehavior(on: repository)
        }
    }

    @Test("Corrupt local JSON stored in SwiftData is returned verbatim without silent fallback or deletion")
    @MainActor
    func corruptBytesReturnedVerbatim() throws {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let corruptBytes = Data("{\"version\": \"corrupted-string\", \"broken\":".utf8)

        let seedContext = ModelContext(container)
        seedContext.insert(
            LocalDashboard(
                stableID: "corrupt-1",
                serverProfileID: "server-1",
                dashboardName: "broken-board",
                title: "Broken Board",
                rawJSON: corruptBytes,
                createdAt: Fixtures.t0,
                updatedAt: Fixtures.t0,
                isBuiltInOverride: false
            )
        )
        try seedContext.save()

        let repository = SwiftDataLocalDashboardRepository(modelContainer: container)
        let fetched = try repository.fetchDashboards(forServerProfileID: "server-1")
        #expect(fetched.count == 1)
        #expect(fetched.first?.stableID == "corrupt-1")
        #expect(fetched.first?.rawJSON == corruptBytes)
    }

    @Test("Opening SwiftData store at an impossible path fails closed without falling back to memory")
    @MainActor
    func storeOpenFailureThrowsFailClosed() throws {
        let tempDir = try makeTempDirectory(prefix: "observe-store-fail")
        defer { try? FileManager.default.removeItem(at: tempDir) }

        let blockingFile = tempDir.appendingPathComponent("not-a-directory")
        try Data("blocker".utf8).write(to: blockingFile)
        let impossibleStoreURL = blockingFile.appendingPathComponent("local-dashboards.store")

        #expect(throws: (any Error).self) {
            _ = try LocalDashboardContainerFactory.makeContainer(url: impossibleStoreURL)
        }
        #expect(throws: (any Error).self) {
            _ = try SwiftDataLocalDashboardRepository.open(url: impossibleStoreURL)
        }
    }

    @Test("deleteAllDashboards removes only records belonging to the removed server profile")
    @MainActor
    func deleteAllDashboardsIsolatesOtherProfiles() throws {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let repository = SwiftDataLocalDashboardRepository(modelContainer: container)

        try repository.upsertDashboard(
            serverProfileID: "server-a",
            stableID: "local-a",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "alpha", title: "Alpha"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        try repository.upsertBuiltInOverride(
            serverProfileID: "server-a",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "Server A On Call"),
            now: Fixtures.t0
        )
        try repository.upsertDashboard(
            serverProfileID: "server-b",
            stableID: "local-b",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "beta", title: "Beta"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )

        try repository.deleteAllDashboards(forServerProfileID: "server-a")

        #expect(try repository.fetchDashboards(forServerProfileID: "server-a").isEmpty)
        let remainingB = try repository.fetchDashboards(forServerProfileID: "server-b")
        #expect(remainingB.count == 1)
        #expect(remainingB.first?.stableID == "local-b")
    }
}

extension LocalDashboardPersistenceTests {
    private func makeTempDirectory(prefix: String) throws -> URL {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("\(prefix)-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    @MainActor
    private func seedTwoServersOnDisk(at storeURL: URL) throws {
        let repo = try SwiftDataLocalDashboardRepository.open(url: storeURL)
        let savedProd = try repo.upsertDashboard(
            serverProfileID: "server-prod",
            stableID: "local-1",
            rawJSON: Fixtures.makeBoardJSON(
                dashboard: "checkout-local",
                title: "Checkout Local",
                extraKey: "preserve-me"
            ),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        #expect(savedProd.createdAt == Fixtures.t0)
        #expect(savedProd.updatedAt == Fixtures.t0)

        try repo.upsertDashboard(
            serverProfileID: "server-staging",
            stableID: "local-1",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "staging-local", title: "Staging Local"),
            isBuiltInOverride: false,
            now: Fixtures.t1
        )
    }

    @MainActor
    private func assertAtomicUpsertBehavior(on repository: any LocalDashboardRepository) throws {
        let created = try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "board-1",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "payments", title: "Payments v1"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        #expect(created.createdAt == Fixtures.t0)

        let updated = try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "board-1",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "payments", title: "Payments v2"),
            isBuiltInOverride: false,
            now: Fixtures.t1
        )
        #expect(updated.createdAt == Fixtures.t0)
        #expect(updated.updatedAt == Fixtures.t1)

        #expect(throws: ObserveError.self) {
            try repository.upsertDashboard(
                serverProfileID: "server-1",
                stableID: "board-1",
                rawJSON: Data("{invalid".utf8),
                isBuiltInOverride: false,
                now: Fixtures.t1.addingTimeInterval(60)
            )
        }

        let fetched = try #require(
            try repository.fetchDashboard(
                serverProfileID: "server-1",
                stableID: "board-1",
                isBuiltInOverride: false
            )
        )
        #expect(fetched == updated)
    }

    @MainActor
    private func assertBuiltInOverrideResetBehavior(on repository: any LocalDashboardRepository) throws {
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-uuid-on-call",
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "My Local On Call Copy"),
            isBuiltInOverride: false,
            now: Fixtures.t0
        )
        let savedOverride = try repository.upsertBuiltInOverride(
            serverProfileID: "server-1",
            builtInID: BuiltInDashboards.onCallID,
            rawJSON: Fixtures.makeBoardJSON(dashboard: "on-call", title: "Customized Built-in On Call"),
            now: Fixtures.t1
        )
        #expect(savedOverride.isBuiltInOverride == true)

        #expect(throws: LocalDashboardRepositoryError.self) {
            try repository.upsertBuiltInOverride(
                serverProfileID: "server-1",
                builtInID: BuiltInDashboards.onCallID,
                rawJSON: Fixtures.makeBoardJSON(dashboard: "other", title: "Other"),
                now: Fixtures.t1
            )
        }
        #expect(throws: LocalDashboardRepositoryError.cannotDeleteBuiltIn(stableID: "on-call")) {
            try repository.deleteDashboard(serverProfileID: "server-1", stableID: BuiltInDashboards.onCallID)
        }

        #expect(try repository.resetOnCallOverride(forServerProfileID: "server-1") == true)
        #expect(
            try repository.fetchDashboard(
                serverProfileID: "server-1",
                stableID: BuiltInDashboards.onCallID,
                isBuiltInOverride: true
            ) == nil
        )
        #expect(
            try repository.fetchDashboard(
                serverProfileID: "server-1",
                stableID: "local-uuid-on-call",
                isBuiltInOverride: false
            )?.title == "My Local On Call Copy"
        )
        #expect(try repository.resetOnCallOverride(forServerProfileID: "server-1") == false)
    }
}
