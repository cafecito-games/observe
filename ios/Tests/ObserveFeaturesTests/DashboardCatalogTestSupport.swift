// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import os

internal enum DashboardCatalogTestFixtures {
    internal static let t0 = Date(timeIntervalSince1970: 1_765_200_000)
    internal static let t1 = Date(timeIntervalSince1970: 1_765_200_300)

    internal static func makeBoardJSON(
        dashboard: String,
        title: String,
        project: String? = nil,
        extraKey: String? = nil,
        noteText: String = "Status"
    ) -> Data {
        let projectFragment = project.map { ", \"project\": \"\($0)\"" } ?? ""
        let extraFragment = extraKey.map { ", \"x_custom\": \"\($0)\"" } ?? ""
        let json = """
            {
              "version": 1,
              "dashboard": "\(dashboard)",
              "title": "\(title)"\(projectFragment),
              "range": "1h",
              "refresh": "30s"\(extraFragment),
              "sections": [
                {
                  "id": "overview",
                  "title": "Overview",
                  "rows": [
                    {
                      "height": "compact",
                      "widgets": [
                        {
                          "type": "note",
                          "title": "\(title)",
                          "markdown": "\(noteText)"
                        }
                      ]
                    }
                  ]
                }
              ]
            }
            """
        return Data(json.utf8)
    }

    internal static func makePublishedRecord(
        name: String,
        title: String,
        revision: Int64,
        project: String? = nil,
        updatedAt: Date = t0,
        updatedBy: String = "ops@example.com",
        noteText: String = "Published"
    ) throws -> DashboardRecord {
        let document = try DashboardDecoder.decodeDocument(
            from: makeBoardJSON(
                dashboard: name,
                title: title,
                project: project,
                noteText: noteText
            )
        )
        return DashboardRecord(
            name: name,
            revision: revision,
            createdAt: t0,
            updatedAt: updatedAt,
            updatedBy: updatedBy,
            document: document
        )
    }

    internal static func makeSummary(
        name: String,
        title: String,
        revision: Int64,
        project: String? = nil,
        updatedAt: Date = t0,
        updatedBy: String = "ops@example.com",
        widgetCount: Int = 1
    ) -> DashboardSummary {
        DashboardSummary(
            name: name,
            title: title,
            project: project,
            revision: revision,
            updatedAt: updatedAt,
            updatedBy: updatedBy,
            widgetCount: widgetCount
        )
    }
}

internal actor CatalogAsyncGate {
    private var arrivedCount = 0
    private var isReleased = false
    private var arrivalWaiters: [(target: Int, continuation: CheckedContinuation<Void, Never>)] = []
    private var releaseWaiters: [CheckedContinuation<Void, Never>] = []

    func arriveAndWait() async {
        arrivedCount += 1
        var remainingWaiters: [(target: Int, continuation: CheckedContinuation<Void, Never>)] = []
        for waiter in arrivalWaiters {
            if arrivedCount >= waiter.target {
                waiter.continuation.resume()
            } else {
                remainingWaiters.append(waiter)
            }
        }
        arrivalWaiters = remainingWaiters

        if isReleased {
            return
        }
        await withCheckedContinuation { continuation in
            releaseWaiters.append(continuation)
        }
    }

    func waitForArrival(count target: Int) async {
        if arrivedCount >= target {
            return
        }
        await withCheckedContinuation { continuation in
            arrivalWaiters.append((target: target, continuation: continuation))
        }
    }

    func releaseAll() {
        isReleased = true
        let waiters = releaseWaiters
        releaseWaiters.removeAll()
        for waiter in waiters {
            waiter.resume()
        }
    }
}

internal final class CatalogConcurrencyTracker: Sendable {
    private struct State: Sendable {
        var current = 0
        var peak = 0
    }

    private let state = OSAllocatedUnfairLock(initialState: State())

    @discardableResult
    func enter() -> Int {
        state.withLock { state in
            state.current += 1
            state.peak = max(state.peak, state.current)
            return state.current
        }
    }

    func leave() {
        state.withLock { state in
            state.current -= 1
        }
    }

    var currentInFlight: Int {
        state.withLock { $0.current }
    }

    var peakInFlight: Int {
        state.withLock { $0.peak }
    }
}

@MainActor
internal struct LoadedRevisionFixture {
    let store: DashboardCatalogStore
    let service: FakeDashboardService
    let boardBRev1: DashboardRecord
    let boardBRev2: DashboardRecord
}

@MainActor
internal struct LoadedPairFixture {
    let store: DashboardCatalogStore
    let service: FakeDashboardService
    let boardARev1: DashboardRecord
    let boardBRev1: DashboardRecord
}

@MainActor
internal struct TwoServerSwitchFixture {
    let store: DashboardCatalogStore
    let repository: SwiftDataLocalDashboardRepository
    let serviceA: FakeDashboardService
    let serverARecord: DashboardRecord
}

extension DashboardCatalogTestFixtures {
    @MainActor
    internal static func makeLoadedRevisionFixture() async throws -> LoadedRevisionFixture {
        let boardARev1 = try makePublishedRecord(name: "board-a", title: "Board A", revision: 1)
        let boardBRev1 = try makePublishedRecord(name: "board-b", title: "Board B v1", revision: 1)
        let boardBRev2 = try makePublishedRecord(name: "board-b", title: "Board B v2", revision: 2)

        let service = FakeDashboardService(
            listResponse: .success([
                makeSummary(name: "board-a", title: "Board A", revision: 1),
                makeSummary(name: "board-b", title: "Board B v1", revision: 1),
            ])
        )
        service.setRecordHandler { request in
            switch request.name {
            case "board-a": return boardARev1
            case "board-b": return boardBRev1
            default: throw ObserveError.notFound(message: request.name)
            }
        }
        let repository = InMemoryLocalDashboardRepository()
        try repository.upsertDashboard(
            serverProfileID: "server-1",
            stableID: "local-1",
            rawJSON: makeBoardJSON(dashboard: "local-board", title: "Local Board"),
            isBuiltInOverride: false,
            now: t0
        )

        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repository
        )
        await store.load()
        return LoadedRevisionFixture(
            store: store,
            service: service,
            boardBRev1: boardBRev1,
            boardBRev2: boardBRev2
        )
    }

    @MainActor
    internal static func makeLoadedPairFixture() async throws -> LoadedPairFixture {
        let boardARev1 = try makePublishedRecord(name: "board-a", title: "Board A", revision: 1)
        let boardBRev1 = try makePublishedRecord(name: "board-b", title: "Board B", revision: 1)
        let service = FakeDashboardService(
            listResponse: .success([
                makeSummary(name: "board-a", title: "Board A", revision: 1),
                makeSummary(name: "board-b", title: "Board B", revision: 1),
            ])
        )
        service.setRecordHandler { request in
            switch request.name {
            case "board-a": return boardARev1
            case "board-b": return boardBRev1
            default: throw ObserveError.notFound(message: request.name)
            }
        }
        let store = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await store.load()
        return LoadedPairFixture(
            store: store,
            service: service,
            boardARev1: boardARev1,
            boardBRev1: boardBRev1
        )
    }

    @MainActor
    internal static func makeTwoServerSwitchFixture() async throws -> TwoServerSwitchFixture {
        let container = try LocalDashboardContainerFactory.makeContainer(inMemory: true)
        let repository = SwiftDataLocalDashboardRepository(modelContainer: container)
        try repository.upsertDashboard(
            serverProfileID: "server-a",
            stableID: "local-a",
            rawJSON: makeBoardJSON(dashboard: "server-a-local", title: "Server A Local"),
            isBuiltInOverride: false,
            now: t0
        )
        try repository.upsertBuiltInOverride(
            serverProfileID: "server-a",
            rawJSON: makeBoardJSON(dashboard: "on-call", title: "Server A On Call"),
            now: t0
        )
        try repository.upsertDashboard(
            serverProfileID: "server-b",
            stableID: "local-b",
            rawJSON: makeBoardJSON(dashboard: "server-b-local", title: "Server B Local"),
            isBuiltInOverride: false,
            now: t0
        )

        let serverARecord = try makePublishedRecord(name: "pub-a", title: "Pub A", revision: 1)
        let serviceA = FakeDashboardService(
            listResponse: .success([makeSummary(name: "pub-a", title: "Pub A", revision: 1)]),
            recordResponse: .success(serverARecord)
        )
        let store = DashboardCatalogStore(
            serverProfileID: "server-a",
            dashboardService: serviceA,
            localRepository: repository
        )
        await store.load()
        return TwoServerSwitchFixture(
            store: store,
            repository: repository,
            serviceA: serviceA,
            serverARecord: serverARecord
        )
    }
}
