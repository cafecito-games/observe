// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("DashboardStore — Log Stream Cap, Lifecycle, Backoff, Deduplication, and Buffer Eviction")
@MainActor
struct DashboardStoreLogStreamTests {
    @Test("At most two log_stream subscriptions open and hidden/collapsed streams never connect")
    func enforcesTwoStreamCapAndVisibilityLifecycle() async {
        let services = FakeObserveServices()
        let ch1 = services.logs.enqueueTailChannel()
        let ch2 = services.logs.enqueueTailChannel()
        let ch3 = services.logs.enqueueTailChannel()
        let sleeper = DashboardSleepController()

        let pos3 = DashboardStoreTestBoards.pos("s1", 0, 2)
        let posCollapsed = DashboardStoreTestBoards.pos("s2", 0, 0)
        let document = DashboardStoreTestBoards.twoSectionStreamCapBoard()

        let store = await DashboardStoreTestBoards.makeStore(for: document, services: services, sleeper: sleeper)
        await store.refresh()
        #expect(services.logs.tailLogsCallCount == 0)

        store.onAppear()
        await ch1.waitUntilConnected()
        await ch2.waitUntilConnected()
        #expect(services.logs.tailLogsCallCount == 2)
        #expect(!ch3.isConnected)
        #expect(store.widgetState(at: pos3) == .planningFailed(.logStreamLimitExceeded(maximum: 2)))
        #expect(store.widgetState(at: posCollapsed) == .collapsed)

        await sleeper.waitUntilSleeps(atLeast: 1)
        sleeper.releaseNext()
        await sleeper.waitUntilSleeps(atLeast: 2)
        #expect(!ch1.isTerminated && !ch2.isTerminated)

        store.setSectionExpanded(false, for: "s1")
        await ch1.waitUntilTerminated()
        await ch2.waitUntilTerminated()
        #expect(store.activeLogStreamKeys.isEmpty)

        store.setSectionExpanded(true, for: "s2")
        await ch3.waitUntilConnected()
        store.handleScenePhaseChange(.background)
        await ch3.waitUntilTerminated()
        #expect(store.activeLogStreamKeys.isEmpty)
        store.onDisappear()
    }

    @Test("Runtime fail-closed guard refuses more than two stream keys from an injected corrupt plan")
    func runtimeDefensivelyCapsCorruptPlanWithMoreThanTwoStreams() async {
        let services = FakeObserveServices()
        let ch1 = services.logs.enqueueTailChannel()
        let ch2 = services.logs.enqueueTailChannel()
        let ch3 = services.logs.enqueueTailChannel()
        let sleeper = DashboardSleepController()

        let pos1 = DashboardStoreTestBoards.pos("s1", 0, 0)
        let pos2 = DashboardStoreTestBoards.pos("s1", 0, 1)
        let pos3 = DashboardStoreTestBoards.pos("s1", 0, 2)
        let board = DashboardStoreTestBoards.singleSectionBoard(id: "corrupt-streams", rows: [[]])
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            sleeper: sleeper,
            planCompiler: DashboardStoreTestBoards.makeCorruptThreeStreamPlanCompiler(positions: [pos1, pos2, pos3])
        )

        store.onAppear()
        await ch1.waitUntilConnected()
        await ch2.waitUntilConnected()

        #expect(services.logs.tailLogsCallCount == 2)
        #expect(!ch3.isConnected)
        #expect(store.widgetState(at: pos3) == .planningFailed(.logStreamLimitExceeded(maximum: 2)))
        store.onDisappear()
    }

    @Test("Log streams reconnect with backoff, deduplicate persisted IDs, and preserve ID-less records")
    func reconnectsWithBackoffDeduplicatesPersistedIDsAndPreservesIDLessRecords() async {
        let services = FakeObserveServices()
        let ch1 = services.logs.enqueueTailChannel()
        let ch2 = services.logs.enqueueTailChannel()
        let ch3 = services.logs.enqueueTailChannel()
        let pollSleeper = DashboardSleepController()
        let backoffSleeper = DashboardSleepController()

        let pos = DashboardStoreTestBoards.pos()
        let board = DashboardStoreTestBoards.singleSectionBoard(
            id: "stream-backoff",
            rows: [[DashboardWidget(position: pos, kind: .known(.logStream), limit: 10)]]
        )
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            sleeper: pollSleeper,
            streamSleeper: backoffSleeper,
            streamReconnectPolicy: LogTailReconnectPolicy(baseDelay: 2, maxDelay: 10, jitterFactor: 0, maxAttempts: 3)
        )

        store.onAppear()
        await ch1.waitUntilConnected()
        ch1.yield(DashboardRuntimeTestFixtures.makeLogRecord(id: 101, offsetSeconds: 10, body: "p-101"))
        ch1.yield(DashboardRuntimeTestFixtures.makeLogRecord(id: nil, offsetSeconds: 15, body: "live-same"))
        ch1.yield(DashboardRuntimeTestFixtures.makeLogRecord(id: nil, offsetSeconds: 15, body: "live-same"))
        await DashboardRuntimeTestFixtures.waitUntil {
            DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)?.entries.count == 3
        }

        ch1.fail(ObserveError.unreachable(message: "socket dropped"))
        await backoffSleeper.waitUntilSleeps(atLeast: 1)
        #expect(backoffSleeper.durations == [.seconds(2)])
        #expect(
            DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)?.streamState
                == .reconnecting(attempt: 1, nextRetryDelay: 2)
        )

        backoffSleeper.releaseNext()
        await ch2.waitUntilConnected()
        ch2.fail(ObserveError.rateLimited(retryAfter: 5, message: "slow down"))
        await backoffSleeper.waitUntilSleeps(atLeast: 2)
        #expect(backoffSleeper.durations == [.seconds(2), .seconds(5)])

        backoffSleeper.releaseNext()
        await ch3.waitUntilConnected()
        ch3.yield(DashboardRuntimeTestFixtures.makeLogRecord(id: 101, offsetSeconds: 10, body: "p-101"))
        ch3.yield(DashboardRuntimeTestFixtures.makeLogRecord(id: 102, offsetSeconds: 20, body: "p-102"))
        await DashboardRuntimeTestFixtures.waitUntil {
            DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)?.entries.count == 4
        }

        let snap = DashboardStoreTestBoards.streamSnapshot(in: store, at: pos)
        #expect(snap?.records.map(\.body) == ["p-102", "live-same", "live-same", "p-101"])
        #expect(Set(snap?.entries.map(\.id) ?? []).count == 4)
        store.onDisappear()
    }

    @Test("Log stream evicts oldest entries at widget limit, caps at 1,000, and triggers reenrollment on 401")
    func evictsOldestRecordsAtBufferLimitAndHandlesStreamReenrollment() async {
        let services = FakeObserveServices()
        let ch1 = services.logs.enqueueTailChannel()
        let ch2 = services.logs.enqueueTailChannel()
        let pollSleeper = DashboardSleepController()
        var reenrollmentErrors: [ObserveError] = []

        let pos1 = DashboardStoreTestBoards.pos("s1", 0, 0)
        let pos2 = DashboardStoreTestBoards.pos("s1", 0, 1)
        let board = DashboardStoreTestBoards.streamEvictionBoard()
        let store = await DashboardStoreTestBoards.makeStore(
            for: board,
            services: services,
            sleeper: pollSleeper,
            onReenrollmentRequired: { reenrollmentErrors.append($0) }
        )

        store.onAppear()
        await ch1.waitUntilConnected()
        await ch2.waitUntilConnected()

        for index in 1...5 {
            ch1.yield(
                DashboardRuntimeTestFixtures.makeLogRecord(
                    id: Int64(index),
                    offsetSeconds: TimeInterval(index * 10),
                    body: "msg-\(index)"
                )
            )
        }
        await DashboardRuntimeTestFixtures.waitUntil {
            DashboardStoreTestBoards.streamSnapshot(in: store, at: pos1)?.records.first?.recordID == 5
        }

        let snap1 = DashboardStoreTestBoards.streamSnapshot(in: store, at: pos1)
        #expect(snap1?.bufferLimit == 3)
        #expect(snap1?.didEvictRecords == true)
        #expect(snap1?.records.map(\.recordID) == [5, 4, 3])
        #expect(DashboardStoreTestBoards.streamSnapshot(in: store, at: pos2)?.bufferLimit == 1_000)

        let pinError = ObserveError.fingerprintMismatch(expected: "aa", actual: "bb")
        ch2.fail(pinError)
        await ch1.waitUntilTerminated()
        #expect(store.isReenrollmentBlocked)
        #expect(store.activeLogStreamKeys.isEmpty)
        #expect(reenrollmentErrors == [pinError])
    }

    @Test("Collapsing a log_stream section cancels its SSE subscription immediately even while metric discovery blocks")
    func collapsingStreamSectionCancelsStreamBeforeSlowDiscoveryCompletes() async {
        let services = FakeObserveServices()
        let streamChannel = services.logs.enqueueTailChannel()
        let discoveryGate = FakeSuspensionGate()
        let discoveryCalls = LockedTestBox(0)
        let sleeper = DashboardSleepController()

        services.metrics.setMetricNamesHandler { project in
            let call = discoveryCalls.withLock { count -> Int in
                count += 1
                return count
            }
            if call >= 2 {
                try await discoveryGate.wait()
            }
            return [
                MetricNameInfo(
                    projectID: project ?? "game-prod",
                    name: "api.latency",
                    type: .distribution,
                    seriesCount: 1,
                    attributes: ["region": ["us-east"]]
                )
            ]
        }
        services.metrics.setMetricQueryHandler { DashboardRuntimeTestFixtures.makeMetricResult(name: $0.name) }

        let posStream = DashboardStoreTestBoards.pos("s1", 0, 0)
        let board = DashboardStoreTestBoards.streamWithDimensionDiscoveryBoard()
        let store = await DashboardStoreTestBoards.makeStore(for: board, services: services, sleeper: sleeper)

        store.onAppear()
        await streamChannel.waitUntilConnected()
        await store.waitForActiveRefresh()

        // Collapse section s1 while the replan's metric discovery stalls on discoveryGate.
        store.setSectionExpanded(false, for: "s1")
        await discoveryGate.waitUntilArrivals(atLeast: 1)
        await streamChannel.waitUntilTerminated()

        #expect(streamChannel.isTerminated)
        #expect(store.activeLogStreamKeys.isEmpty)
        #expect(store.widgetState(at: posStream) == .collapsed)

        discoveryGate.releaseAll()
        await store.waitForActiveRefresh()
        store.onDisappear()
    }
}
