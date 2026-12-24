// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

private func isExecutingOnMainThread() -> Bool {
    Thread.isMainThread
}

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

/// Deterministic, non-blocking synchronization barrier for holding an off-MainActor waterfall build
/// in flight until a test explicitly releases it, ignoring task cancellation just like synchronous
/// CPU-bound waterfall construction.
private final class TestBuildBarrier: Sendable {
    private struct EnterOutcome: Sendable {
        let alreadyReleased: Bool
        let entryWaiters: [CheckedContinuation<Void, Never>]
    }

    private struct State: Sendable {
        var entered: Bool = false
        var released: Bool = false
        var entryWaiters: [CheckedContinuation<Void, Never>] = []
        var releaseWaiters: [CheckedContinuation<Void, Never>] = []
    }

    private let state = LockedBox(State())

    func enterAndWaitForRelease() async {
        await withCheckedContinuation { continuation in
            let outcome = state.withLock { state -> EnterOutcome in
                state.entered = true
                let waiters = state.entryWaiters
                state.entryWaiters.removeAll()
                if state.released {
                    return EnterOutcome(alreadyReleased: true, entryWaiters: waiters)
                }
                state.releaseWaiters.append(continuation)
                return EnterOutcome(alreadyReleased: false, entryWaiters: waiters)
            }
            for waiter in outcome.entryWaiters {
                waiter.resume()
            }
            if outcome.alreadyReleased {
                continuation.resume()
            }
        }
    }

    func waitUntilEntered() async {
        await withCheckedContinuation { continuation in
            let alreadyEntered = state.withLock { state -> Bool in
                if state.entered {
                    return true
                }
                state.entryWaiters.append(continuation)
                return false
            }
            if alreadyEntered {
                continuation.resume()
            }
        }
    }

    func release() {
        let waiters = state.withLock { state -> [CheckedContinuation<Void, Never>] in
            state.released = true
            let current = state.releaseWaiters
            state.releaseWaiters.removeAll()
            return current
        }
        for waiter in waiters {
            waiter.resume()
        }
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
                    flags.append(isExecutingOnMainThread())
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
        defer { gate.open() }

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
        let buildBarrier = TestBuildBarrier()
        let builtOffMainThread = LockedBox<Bool>(false)

        let store = TraceStore(
            traceID: fixture.traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                builtOffMainThread.withLock { $0 = !isExecutingOnMainThread() }
                let waterfall = TraceWaterfallBuilder.build(from: bundle)
                await buildBarrier.enterAndWaitForRelease()
                return waterfall
            }
        )

        let loadTask = Task {
            await store.load()
        }
        defer { buildBarrier.release() }

        await buildBarrier.waitUntilEntered()
        #expect(store.state.isLoading)

        store.cancelPendingWork()
        buildBarrier.release()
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

        let staleBuildBarrier = TestBuildBarrier()
        let store = TraceStore(
            traceID: traceID,
            timeRange: .last1Hour,
            traceService: fakeService,
            waterfallBuilder: { bundle in
                let waterfall = TraceWaterfallBuilder.build(from: bundle)
                if bundle.transactions.first?.spanID == "stale-root" {
                    await staleBuildBarrier.enterAndWaitForRelease()
                }
                return waterfall
            }
        )

        let firstLoad = Task { await store.load() }
        defer {
            staleBuildBarrier.release()
            secondFetchGate.open()
        }

        await staleBuildBarrier.waitUntilEntered()

        let secondLoad = Task { await store.load() }
        await secondFetchGate.waitUntilArrivals(atLeast: 1)

        staleBuildBarrier.release()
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
