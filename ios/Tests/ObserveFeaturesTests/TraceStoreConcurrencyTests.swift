// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

private final class LockedBox<Value: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: Value

    init(_ initialValue: Value) {
        self.storage = initialValue
    }

    func withLock<Result>(_ body: (inout Value) -> Result) -> Result {
        lock.lock()
        defer { lock.unlock() }
        return body(&storage)
    }
}

@Suite("TraceStore Off-MainActor Building & Concurrency")
@MainActor
struct TraceStoreConcurrencyTests {
    @Test("Builds waterfall off MainActor during load and refresh")
    func buildsWaterfallOffMainActorDuringLoadAndRefresh() async throws {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let fakeService = FakeTraceService(traceResponse: .success(fixture.bundle))
        let recordedMainThreadFlags = LockedBox<[Bool]>([])

        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                recordedMainThreadFlags.withLock { flags in
                    flags.append(Thread.isMainThread)
                }
                return TraceWaterfallBuilder.build(from: bundle)
            }
        )

        await store.load()
        #expect(store.waterfall?.traceID == fixture.traceID)
        #expect(store.waterfall?.rows.count == 3)

        await store.refresh()
        #expect(store.isRefreshing == false)
        #expect(store.waterfall?.traceID == fixture.traceID)

        let flags = recordedMainThreadFlags.withLock { $0 }
        #expect(flags == [false, false])
    }

    @Test("Cancelling pending work during fetch skips waterfall construction and preserves loading state")
    func cancelPendingWorkDuringFetchSkipsWaterfallBuild() async {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let gate = FakeSuspensionGate()
        let fakeService = FakeTraceService()
        fakeService.setTraceHandler { _ in
            try? await gate.wait()
            return fixture.bundle
        }
        let buildCallCount = LockedBox<Int>(0)

        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                buildCallCount.withLock { $0 += 1 }
                return TraceWaterfallBuilder.build(from: bundle)
            }
        )

        let loadTask = Task {
            await store.load()
        }
        await gate.waitUntilArrivals(atLeast: 1)
        #expect(store.state.isLoading)

        store.cancelPendingWork()
        gate.open()
        await loadTask.value

        #expect(buildCallCount.withLock { $0 } == 0)
        #expect(store.waterfall == nil)
        #expect(store.state.isLoading)
    }

    @Test("Cancelling pending work while waterfall build is in flight discards the stale waterfall")
    func cancelPendingWorkDuringBuildDiscardsResult() async {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let fakeService = FakeTraceService(traceResponse: .success(fixture.bundle))
        let buildEnteredGate = FakeSuspensionGate(initiallyOpen: false)
        let allowBuildFinish = DispatchSemaphore(value: 0)
        let builtOffMainThread = LockedBox<Bool>(false)

        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                builtOffMainThread.withLock { $0 = !Thread.isMainThread }
                let waterfall = TraceWaterfallBuilder.build(from: bundle)
                buildEnteredGate.open()
                if !Thread.isMainThread {
                    _ = allowBuildFinish.wait(timeout: .now() + .seconds(5))
                }
                return waterfall
            }
        )

        let loadTask = Task {
            await store.load()
        }
        while !buildEnteredGate.isOpen {
            await Task.yield()
        }

        store.cancelPendingWork()
        allowBuildFinish.signal()
        await loadTask.value

        #expect(builtOffMainThread.withLock { $0 } == true)
        #expect(store.waterfall == nil)
        #expect(store.state.isLoading)
    }

    @Test("Newer load supersedes an in-flight off-MainActor waterfall build")
    func newerLoadSupersedesInFlightBuild() async throws {
        let traceID = "trace-supersede"
        let staleBundle = makeSingleTransactionBundle(traceID: traceID, spanID: "stale-root", name: "GET /stale")
        let freshBundle = makeSingleTransactionBundle(traceID: traceID, spanID: "fresh-root", name: "GET /fresh")

        let secondFetchGate = FakeSuspensionGate()
        let fetchAttempt = LockedBox<Int>(0)
        let fakeService = FakeTraceService()
        fakeService.setTraceHandler { _ in
            let attempt = fetchAttempt.withLock { count -> Int in
                count += 1
                return count
            }
            if attempt == 1 {
                return staleBundle
            }
            try await secondFetchGate.wait()
            return freshBundle
        }

        let staleBuildEntered = LockedBox<Bool>(false)
        let allowStaleBuildFinish = DispatchSemaphore(value: 0)
        let store = TraceStore(
            traceID: traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                let waterfall = TraceWaterfallBuilder.build(from: bundle)
                if bundle.transactions.first?.spanID == "stale-root" {
                    staleBuildEntered.withLock { $0 = true }
                    if !Thread.isMainThread {
                        _ = allowStaleBuildFinish.wait(timeout: .now() + .seconds(5))
                    }
                }
                return waterfall
            }
        )

        let firstLoad = Task { await store.load() }
        while !staleBuildEntered.withLock({ $0 }) {
            await Task.yield()
        }

        let secondLoad = Task { await store.load() }
        await secondFetchGate.waitUntilArrivals(atLeast: 1)

        allowStaleBuildFinish.signal()
        await firstLoad.value
        #expect(store.waterfall == nil)

        secondFetchGate.open()
        await secondLoad.value

        let waterfall = try #require(store.waterfall)
        #expect(waterfall.title == "GET /fresh")
        #expect(waterfall.rows.map(\.spanID) == ["fresh-root"])
        #expect(store.selectedSpanID == "fresh-root")
    }

    private func makeSingleTransactionBundle(traceID: String, spanID: String, name: String) -> TraceBundle {
        let transaction = TraceTestSupport.transaction(
            .init(
                id: spanID,
                traceID: traceID,
                name: name,
                operation: "http.server",
                durationMs: 120,
                service: "api"
            )
        )
        return TraceBundle(traceID: traceID, transactions: [transaction], logs: [], events: [])
    }
}
