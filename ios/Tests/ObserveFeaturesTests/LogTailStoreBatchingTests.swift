// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

private final class LockedFlag: Sendable {
    private let lock = NSLock()
    private nonisolated(unsafe) var value = false

    func set() {
        lock.withLock { value = true }
    }

    var isSet: Bool {
        lock.withLock { value }
    }
}

internal actor ControllableBatchGate {
    private var sleepCount = 0
    private var sleepWaiters: [(target: Int, continuation: CheckedContinuation<Void, Never>)] = []
    private var releaseWaiters: [CheckedContinuation<Void, any Error>] = []
    private var pendingPermits = 0

    func sleep(for _: Duration) async throws {
        sleepCount += 1
        let ready = sleepWaiters.filter { sleepCount >= $0.target }
        sleepWaiters.removeAll { sleepCount >= $0.target }
        for waiter in ready {
            waiter.continuation.resume()
        }
        if pendingPermits > 0 {
            pendingPermits -= 1
            return
        }
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, any Error>) in
                if Task.isCancelled {
                    continuation.resume(throwing: CancellationError())
                } else {
                    releaseWaiters.append(continuation)
                }
            }
        } onCancel: {
            Task { await self.cancelWaiters() }
        }
    }

    func waitUntilSleeps(atLeast target: Int) async {
        if sleepCount >= target {
            return
        }
        await withCheckedContinuation { continuation in
            sleepWaiters.append((target: target, continuation: continuation))
        }
    }

    func releaseNext() {
        if !releaseWaiters.isEmpty {
            let waiter = releaseWaiters.removeFirst()
            waiter.resume()
        } else {
            pendingPermits += 1
        }
    }

    private func cancelWaiters() {
        let pending = releaseWaiters
        releaseWaiters.removeAll()
        for waiter in pending {
            waiter.resume(throwing: CancellationError())
        }
    }
}

@Suite("LogTailStore Live Batching and Overlap")
@MainActor
struct LogTailStoreBatchingTests {
    @Test("Coalesces bursty SSE arrivals into one UI publish while preserving order, expansion, and buffer limit")
    func coalescesBurstySSEIntoSinglePublishAndPreservesInvariants() async throws {
        let initial = (1...20).reversed().map { index in
            LogTailTestSupport.makeRecord(id: Int64(index), offsetSeconds: TimeInterval(index))
        }
        let fakeLogs = FakeLogService(response: .success(LogPage(logs: initial, nextCursor: nil, hasMore: false)))
        let channel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = Self.makeBatchedStore(fakeLogs: fakeLogs, maxBufferCount: 25, batchGate: batchGate)
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 20 }

        let keptID = try #require(store.entries.first { $0.record.recordID == 16 }?.id)
        let evictedID = try #require(store.entries.first { $0.record.recordID == 15 }?.id)
        store.toggleExpanded(recordID: keptID)
        store.toggleExpanded(recordID: evictedID)

        let entriesInvalidated = LockedFlag()
        withObservationTracking {
            _ = store.entries
        } onChange: {
            entriesInvalidated.set()
        }

        let burst = (21...40).map { index in
            LogTailTestSupport.makeRecord(id: Int64(index), offsetSeconds: TimeInterval(index))
        }
        channel.yield(contentsOf: burst)
        await batchGate.waitUntilSleeps(atLeast: 1)
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 20 }

        #expect(!entriesInvalidated.isSet)
        #expect(store.livePublishCount == 0)
        #expect(store.entries.first?.record.recordID == 20)

        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { store.livePublishCount == 1 }

        #expect(entriesInvalidated.isSet)
        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.entries.count == 25)
        #expect(store.entries.map(\.record.recordID) == Array((16...40).reversed()).map(Int64.init))
        #expect(store.isExpanded(recordID: keptID))
        #expect(!store.isExpanded(recordID: evictedID))
    }

    @Test("Handles out-of-order arrivals, pagination overlap, and ID-less duplicates inside a pending batch")
    func handlesOutOfOrderPaginationOverlapAndIDLessDuplicates() async {
        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(
            .success(
                LogPage(
                    logs: [
                        LogTailTestSupport.makeRecord(id: 20, offsetSeconds: 20, body: "page1-20"),
                        LogTailTestSupport.makeRecord(id: 10, offsetSeconds: 10, body: "page1-10"),
                    ],
                    nextCursor: "cur-2",
                    hasMore: true
                )
            )
        )
        fakeLogs.enqueueResponse(
            .success(
                LogPage(
                    logs: [
                        LogTailTestSupport.makeRecord(id: 10, offsetSeconds: 10, body: "page2-10-overlap"),
                        LogTailTestSupport.makeRecord(id: 5, offsetSeconds: 5, body: "page2-5"),
                    ],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let channel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = Self.makeBatchedStore(fakeLogs: fakeLogs, maxBufferCount: 10, pageSize: 2, batchGate: batchGate)
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        let row10ID = store.entries[1].id
        store.toggleExpanded(recordID: row10ID)
        Self.yieldOverlapAndIDLessBurst(into: channel)
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 5 }

        store.loadOlderPage()
        await LogTailTestSupport.waitUntil { !store.isLoadingMoreHistory && store.entries.count == 3 }
        #expect(store.entries.map(\.record.body) == ["page1-20", "page2-10-overlap", "page2-5"])

        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { store.livePublishCount == 1 }

        let expectedBodies = [
            "newest-30", "page1-20", "same-idless", "same-idless",
            "out-of-order-12", "live-10-overlap", "page2-5",
        ]
        #expect(store.entries.map(\.record.body) == expectedBodies)
        #expect(Set(store.entries.map(\.id)).count == 7)
        #expect(store.isExpanded(recordID: row10ID))
    }

    @Test("Bounds staged pending live batch memory under extreme burst and retains newest entries")
    func boundsPendingLiveBatchUnderExtremeBurst() async {
        let fakeLogs = FakeLogService(response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false)))
        let channel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = Self.makeBatchedStore(fakeLogs: fakeLogs, maxBufferCount: 5, batchGate: batchGate)
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()

        let records = (1...50).map { index in
            LogTailTestSupport.makeRecord(id: Int64(index), offsetSeconds: TimeInterval(index))
        }
        channel.yield(contentsOf: records)
        await batchGate.waitUntilSleeps(atLeast: 1)
        await LogTailTestSupport.waitUntil { store.nextArrivalSequence == 50 }

        #expect(store.pendingLiveBatchCount <= store.maxBufferCount * 2)
        #expect(store.livePublishCount == 0)

        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { store.livePublishCount == 1 }

        #expect(store.entries.map(\.record.recordID) == [50, 49, 48, 47, 46])
        #expect(store.pendingLiveBatchCount == 0)
    }

    @Test("Compaction during a burst preserves persisted-ID replacement even when revised timestamp is older")
    func compactionPreservesPersistedReplacementWithRevisedTimestamp() async throws {
        let fakeLogs = FakeLogService(
            response: .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 30, body: "v1-t30")],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let channel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = Self.makeBatchedStore(fakeLogs: fakeLogs, maxBufferCount: 1, batchGate: batchGate)
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        let row1ID = try #require(store.entries.first?.id)
        store.toggleExpanded(recordID: row1ID)

        channel.yield(LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10, body: "v2-t10"))
        channel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 20, body: "row2-t20"))
        await batchGate.waitUntilSleeps(atLeast: 1)
        await LogTailTestSupport.waitUntil { store.nextArrivalSequence == 3 }

        #expect(store.livePublishCount == 0)
        #expect(store.entries.map(\.record.body) == ["v1-t30"])

        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { store.livePublishCount == 1 }

        #expect(store.entries.map(\.record.recordID) == [2])
        #expect(store.entries.map(\.record.body) == ["row2-t20"])
        #expect(!store.isExpanded(recordID: row1ID))
    }

    @Test("Reduces UI publish count on a 1,000-entry populated store under bursty SSE traffic")
    func reducesPublishCountOnFullBufferBurst() async {
        let initial = (1...1_000).reversed().map { index in
            LogTailTestSupport.makeRecord(id: Int64(index), offsetSeconds: TimeInterval(index))
        }
        let burst = (1_001...1_200).map { index in
            LogTailTestSupport.makeRecord(id: Int64(index), offsetSeconds: TimeInterval(index))
        }

        let unbatchedLogs = FakeLogService(response: .success(LogPage(logs: initial, nextCursor: nil, hasMore: false)))
        let unbatchedChannel = unbatchedLogs.enqueueTailChannel()
        let unbatchedStore = LogTailStore(
            logService: unbatchedLogs,
            maxBufferCount: 1_000,
            liveBatchInterval: .zero,
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(2_000) }
        )
        defer { unbatchedStore.stop() }

        let batchedLogs = FakeLogService(response: .success(LogPage(logs: initial, nextCursor: nil, hasMore: false)))
        let batchedChannel = batchedLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()
        let batchedStore = Self.makeBatchedStore(fakeLogs: batchedLogs, maxBufferCount: 1_000, batchGate: batchGate)
        defer { batchedStore.stop() }

        unbatchedStore.start()
        batchedStore.start()
        await unbatchedChannel.waitUntilConnected()
        await batchedChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil {
            unbatchedStore.entries.count == 1_000 && batchedStore.entries.count == 1_000
        }

        unbatchedChannel.yield(contentsOf: burst)
        batchedChannel.yield(contentsOf: burst)
        await LogTailTestSupport.waitUntil { unbatchedStore.livePublishCount == 200 }
        await LogTailTestSupport.waitUntil { batchedStore.pendingLiveBatchCount == 200 }
        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { batchedStore.livePublishCount == 1 }

        #expect(unbatchedStore.livePublishCount == 200)
        #expect(batchedStore.livePublishCount == 1)
        #expect(batchedStore.entries.map(\.id) == unbatchedStore.entries.map(\.id))
        #expect(batchedStore.entries.count == 1_000)
    }

    private static func makeBatchedStore(
        fakeLogs: FakeLogService,
        maxBufferCount: Int,
        pageSize: Int = LogTailStore.defaultPageSize,
        batchGate: ControllableBatchGate
    ) -> LogTailStore {
        LogTailStore(
            logService: fakeLogs,
            maxBufferCount: maxBufferCount,
            pageSize: pageSize,
            liveBatchInterval: .milliseconds(50),
            liveBatchSleep: { duration in try await batchGate.sleep(for: duration) },
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(2_000) }
        )
    }

    private static func yieldOverlapAndIDLessBurst(into channel: FakeLogTailChannel) {
        let idless = LogRecord(
            recordID: nil,
            timestamp: LogTailTestSupport.baseTimestamp.addingTimeInterval(15),
            projectID: "1",
            level: .error,
            service: "checkout-api",
            body: "same-idless"
        )
        channel.yield(LogTailTestSupport.makeRecord(id: 10, offsetSeconds: 10, body: "live-10-overlap"))
        channel.yield(idless)
        channel.yield(idless)
        channel.yield(LogTailTestSupport.makeRecord(id: 12, offsetSeconds: 12, body: "out-of-order-12"))
        channel.yield(LogTailTestSupport.makeRecord(id: 30, offsetSeconds: 30, body: "newest-30"))
    }
}
