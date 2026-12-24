// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("DashboardCatalogStore Profile Switching, First-Load Failure & Retry Limits")
struct DashboardCatalogSwitchingAndRetryTests {
    private typealias Fixtures = DashboardCatalogTestFixtures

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

    @Test("First-load published list failure puts catalogState into .failed and recovers cleanly on retry")
    @MainActor
    func firstLoadPublishedListFailureFailsCatalogAndRecoversOnRetry() async throws {
        let board = try Fixtures.makePublishedRecord(name: "checkout", title: "Checkout", revision: 1)
        let service = FakeDashboardService(
            listResponse: .failure(.unreachable(message: "offline")),
            recordResponse: .success(board)
        )
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )

        await store.load()

        #expect(store.catalogState == .failed(.unreachable(message: "offline")))
        #expect(store.publishedListState == .failed(.unreachable(message: "offline")))
        #expect(store.publishedRefreshError == .unreachable(message: "offline"))
        #expect(store.entries.isEmpty)

        // Local reload while first-load published list is failed must not mask the failure.
        store.reloadLocalEntries()
        #expect(store.catalogState == .failed(.unreachable(message: "offline")))

        // Retry recovers cleanly once the server responds.
        service.setListResponse(
            .success([Fixtures.makeSummary(name: "checkout", title: "Checkout", revision: 1)])
        )
        await store.retry()

        #expect(store.catalogState.isLoaded)
        #expect(store.publishedRefreshError == nil)
        #expect(
            store.entry(for: DashboardCatalogID(source: .published, stableID: "checkout"))?.documentState.value
                == board.document
        )
    }

    @Test("Concurrent per-entry retryEntry calls share the four-request maximum concurrency limit")
    @MainActor
    func concurrentRetryEntryCallsRespectFourRequestLimit() async throws {
        let totalBoards = 6
        let (summaries, records) = try makeBatch(prefix: "retry", count: totalBoards)
        let service = FakeDashboardService(
            listResponse: .success(summaries),
            recordResponse: .failure(.serverError(statusCode: 503, message: "initial fail"))
        )
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await store.load()

        let tracker = CatalogConcurrencyTracker()
        let firstWaveGate = CatalogAsyncGate()
        service.setRecordHandler { request in
            let current = tracker.enter()
            if current <= 4 {
                await firstWaveGate.arriveAndWait()
            }
            defer { tracker.leave() }
            guard let record = records[request.name] else {
                throw ObserveError.notFound(message: request.name)
            }
            return record
        }

        let retryTasks = summaries.map { summary in
            Task { @MainActor in
                await store.retryEntry(id: DashboardCatalogID(source: .published, stableID: summary.name))
            }
        }

        await firstWaveGate.waitForArrival(count: 4)
        try await Task.sleep(for: .milliseconds(30))
        #expect(tracker.currentInFlight == 4)
        #expect(tracker.peakInFlight == 4)

        await firstWaveGate.releaseAll()
        for task in retryTasks {
            await task.value
        }

        #expect(tracker.peakInFlight == 4)
        let published = store.entries.filter { $0.source == .published }
        #expect(published.count == totalBoards)
        #expect(published.allSatisfy { $0.documentState.isLoaded })
    }

    private func makeBatch(
        prefix: String,
        count: Int
    ) throws -> ([DashboardSummary], [String: DashboardRecord]) {
        let summaries = (0..<count).map { index in
            Fixtures.makeSummary(
                name: String(format: "%@-%02d", prefix, index),
                title: String(format: "%@ %02d", prefix.capitalized, index),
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
        return (summaries, records)
    }
}
