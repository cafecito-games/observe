// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardCatalogStore Hydration, Caching & Profile Switching")
struct DashboardCatalogHydrationTests {
    private typealias Fixtures = DashboardCatalogTestFixtures

    @Test("Two-phase refresh publishes merged summary list before hydration completes")
    @MainActor
    func twoPhaseRefreshPublishesSummariesPromptly() async throws {
        let gate = CatalogAsyncGate()
        let record = try Fixtures.makePublishedRecord(name: "checkout", title: "Checkout", revision: 1)

        let service = FakeDashboardService(
            listResponse: .success([Fixtures.makeSummary(name: "checkout", title: "Checkout", revision: 1)])
        )
        service.setRecordHandler { _ in
            await gate.arriveAndWait()
            return record
        }

        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        let loadTask = Task { @MainActor in await store.load() }
        await gate.waitForArrival(count: 1)

        #expect(store.catalogState.isLoaded)
        #expect(store.builtInOnCallEntry?.documentState.isLoaded == true)
        let pending = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "checkout"))
        )
        #expect(pending.badgeText == "PUB")
        #expect(pending.documentState.isLoading)
        #expect(pending.isHydrating == true)

        await gate.releaseAll()
        await loadTask.value

        let hydrated = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "checkout"))
        )
        #expect(hydrated.documentState.value == record.document)
        #expect(hydrated.isHydrating == false)
    }

    @Test("Hydration enforces four-request maximum concurrency across published boards")
    @MainActor
    func hydrationCapsConcurrencyAtFour() async throws {
        let totalBoards = 10
        let summaries = (0..<totalBoards).map { index in
            Fixtures.makeSummary(
                name: String(format: "board-%02d", index),
                title: String(format: "Board %02d", index),
                revision: 1
            )
        }
        let records = try Dictionary(
            uniqueKeysWithValues: summaries.map { summary in
                (
                    summary.name,
                    try Fixtures.makePublishedRecord(name: summary.name, title: summary.title, revision: 1)
                )
            }
        )
        let tracker = CatalogConcurrencyTracker()
        let firstWaveGate = CatalogAsyncGate()
        let service = FakeDashboardService(listResponse: .success(summaries))
        service.setRecordHandler { request in
            let current = tracker.enter()
            if current <= 4 {
                await firstWaveGate.arriveAndWait()
            } else {
                try? await Task.sleep(for: .milliseconds(5))
            }
            defer { tracker.leave() }
            guard let record = records[request.name] else {
                throw ObserveError.notFound(message: request.name)
            }
            return record
        }

        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        let loadTask = Task { @MainActor in await store.load() }

        await firstWaveGate.waitForArrival(count: 4)
        try await Task.sleep(for: .milliseconds(30))
        #expect(tracker.currentInFlight == 4)
        #expect(tracker.peakInFlight == 4)

        await firstWaveGate.releaseAll()
        await loadTask.value

        #expect(tracker.peakInFlight == 4)
        #expect(service.getDashboardCallCount == totalBoards)
        let published = store.entries.filter { $0.source == .published }
        #expect(published.count == totalBoards)
        #expect(published.allSatisfy { $0.documentState.isLoaded })
    }

    @Test("Reuses unchanged revisions, atomically swaps changed revisions, and drops removed published summaries")
    @MainActor
    func revisionCacheReuseAtomicSwapAndRemoval() async throws {
        let fixture = try await Fixtures.makeLoadedRevisionFixture()
        let store = fixture.store
        let service = fixture.service
        #expect(service.getDashboardCallCount == 2)

        let rev2Gate = CatalogAsyncGate()
        service.setListResponse(
            .success([
                Fixtures.makeSummary(name: "board-a", title: "Board A", revision: 1),
                Fixtures.makeSummary(name: "board-b", title: "Board B v2", revision: 2),
            ])
        )
        service.setRecordHandler { request in
            if request.name == "board-b" && request.expectedRevision == 2 {
                await rev2Gate.arriveAndWait()
                return fixture.boardBRev2
            }
            throw ObserveError.notFound(message: "unexpected fetch for \(request.name)")
        }

        let refreshTask = Task { @MainActor in await store.refresh() }
        await rev2Gate.waitForArrival(count: 1)

        let midRefreshB = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "board-b"))
        )
        #expect(midRefreshB.revision == 1)
        #expect(midRefreshB.documentState.value == fixture.boardBRev1.document)
        #expect(midRefreshB.isHydrating == true)

        await rev2Gate.releaseAll()
        await refreshTask.value

        #expect(service.getDashboardCallCount == 3)
        let swappedB = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "board-b"))
        )
        #expect(swappedB.revision == 2)
        #expect(swappedB.documentState.value == fixture.boardBRev2.document)

        service.setListResponse(.success([Fixtures.makeSummary(name: "board-a", title: "Board A", revision: 1)]))
        await store.refresh()

        #expect(store.entry(for: DashboardCatalogID(source: .published, stableID: "board-b")) == nil)
        #expect(store.entry(for: DashboardCatalogID(source: .published, stableID: "board-a")) != nil)
        #expect(store.entry(for: DashboardCatalogID(source: .local, stableID: "local-1")) != nil)
        #expect(store.builtInOnCallEntry != nil)
    }

    @Test("Retains last-good catalog on list failure and isolates per-board hydration failures")
    @MainActor
    func failureIsolationAndLastGoodRetention() async throws {
        let fixture = try await Fixtures.makeLoadedPairFixture()
        let store = fixture.store
        let service = fixture.service

        service.setListResponse(.failure(.unreachable(message: "offline")))
        await store.refresh()

        #expect(store.publishedRefreshError == .unreachable(message: "offline"))
        #expect(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "board-a"))?.documentState.value
                == fixture.boardARev1.document
        )
        #expect(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "board-b"))?.documentState.value
                == fixture.boardBRev1.document
        )

        service.setListResponse(
            .success([
                Fixtures.makeSummary(name: "board-a", title: "Board A", revision: 1),
                Fixtures.makeSummary(name: "board-b", title: "Board B v2", revision: 2),
                Fixtures.makeSummary(name: "board-c", title: "Board C", revision: 1),
            ])
        )
        service.setRecordHandler { request in
            switch request.name {
            case "board-b": throw ObserveError.serverError(statusCode: 503, message: "busy")
            case "board-c": throw ObserveError.notFound(message: "deleted")
            default: throw ObserveError.notFound(message: request.name)
            }
        }

        await store.refresh()
        #expect(store.publishedRefreshError == nil)

        let entryA = try #require(store.entry(for: DashboardCatalogID(source: .published, stableID: "board-a")))
        #expect(entryA.documentState.value == fixture.boardARev1.document)
        #expect(entryA.refreshError == nil)

        let entryB = try #require(store.entry(for: DashboardCatalogID(source: .published, stableID: "board-b")))
        #expect(entryB.revision == 1)
        #expect(entryB.documentState.value == fixture.boardBRev1.document)
        #expect(entryB.refreshError == .serverError(statusCode: 503, message: "busy"))

        let entryC = try #require(store.entry(for: DashboardCatalogID(source: .published, stableID: "board-c")))
        #expect(entryC.documentState == .failed(.notFound(message: "deleted")))
        #expect(entryC.lastGoodDocument == nil)
    }

    @Test("Stale hydration completion from an older refresh generation cannot replace a newer revision")
    @MainActor
    func staleHydrationCannotOverwriteNewerRevision() async throws {
        let rev1Gate = CatalogAsyncGate()
        let boardRev1 = try Fixtures.makePublishedRecord(name: "payments", title: "Payments Rev 1", revision: 1)
        let boardRev2 = try Fixtures.makePublishedRecord(name: "payments", title: "Payments Rev 2", revision: 2)

        let service = FakeDashboardService(
            listResponse: .success([Fixtures.makeSummary(name: "payments", title: "Payments Rev 1", revision: 1)])
        )
        service.setRecordHandler { request in
            if request.expectedRevision == 1 {
                await rev1Gate.arriveAndWait()
                return boardRev1
            }
            return boardRev2
        }

        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        let staleRefreshTask = Task { @MainActor in await store.load() }
        await rev1Gate.waitForArrival(count: 1)

        service.setListResponse(
            .success([Fixtures.makeSummary(name: "payments", title: "Payments Rev 2", revision: 2)])
        )
        await store.refresh()
        #expect(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "payments"))?.revision == 2
        )

        await rev1Gate.releaseAll()
        await staleRefreshTask.value

        let afterStale = try #require(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "payments"))
        )
        #expect(afterStale.revision == 2)
        #expect(afterStale.documentState.value == boardRev2.document)
    }
}

extension DashboardCatalogHydrationTests {
    @Test("Switching and removing server profiles prevents local and published catalog leakage")
    @MainActor
    func serverSwitchingAndRemovalIsolation() async throws {
        let fixture = try await Fixtures.makeTwoServerSwitchFixture()
        let store = fixture.store
        #expect(store.builtInOnCallEntry?.title == "Server A On Call")
        let serverBRecord = try Fixtures.makePublishedRecord(name: "pub-b", title: "Pub B", revision: 1)
        let serviceB = FakeDashboardService(
            listResponse: .success([Fixtures.makeSummary(name: "pub-b", title: "Pub B", revision: 1)]),
            recordResponse: .success(serverBRecord)
        )

        let slowGate = CatalogAsyncGate()
        fixture.serviceA.setListResponse(
            .success([Fixtures.makeSummary(name: "pub-a", title: "Pub A v2", revision: 2)])
        )
        fixture.serviceA.setRecordHandler { _ in
            await slowGate.arriveAndWait()
            return fixture.serverARecord
        }
        let serverARefresh = Task { @MainActor in await store.refresh() }
        await slowGate.waitForArrival(count: 1)

        store.switchServer(serverProfileID: "server-b", dashboardService: serviceB)
        #expect(store.entries.isEmpty)
        #expect(store.catalogState.isIdle)

        await store.load()
        await slowGate.releaseAll()
        await serverARefresh.value

        #expect(store.builtInOnCallEntry?.title == "On call")
        #expect(store.builtInOnCallEntry?.hasBuiltInOverride == false)
        #expect(store.entry(for: DashboardCatalogID(source: .local, stableID: "local-a")) == nil)
        #expect(store.entry(for: DashboardCatalogID(source: .published, stableID: "pub-a")) == nil)
        #expect(store.entry(for: DashboardCatalogID(source: .local, stableID: "local-b")) != nil)
        #expect(store.entry(for: DashboardCatalogID(source: .published, stableID: "pub-b")) != nil)

        try store.clearForRemovedServer(serverProfileID: "server-a")
        #expect(try fixture.repository.fetchDashboards(forServerProfileID: "server-a").isEmpty)
        #expect(try fixture.repository.fetchDashboards(forServerProfileID: "server-b").count == 1)
    }
}
