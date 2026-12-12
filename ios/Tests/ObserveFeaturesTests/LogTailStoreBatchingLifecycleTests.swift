// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("LogTailStore Batching Pause, Resume, and Cancellation")
@MainActor
struct LogTailStoreBatchingLifecycleTests {
    @Test("Pause flushes staged pre-pause live rows and resume flushes staged paused rows synchronously")
    func pauseAndResumeFlushStagedBatchesWithoutLoss() async {
        let fakeLogs = FakeLogService(
            response: .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 1)],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let channel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            liveBatchInterval: .milliseconds(50),
            liveBatchSleep: { duration in try await batchGate.sleep(for: duration) },
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        channel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 2))
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 1 }
        #expect(store.entries.map(\.record.recordID) == [1])

        store.pause()
        #expect(store.isPaused)
        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.entries.map(\.record.recordID) == [2, 1])

        channel.yield(LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 3))
        channel.yield(LogTailTestSupport.makeRecord(id: 4, offsetSeconds: 4))
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 2 }
        #expect(store.entries.map(\.record.recordID) == [2, 1])

        store.resume()
        #expect(!store.isPaused)
        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.pendingBufferedCount == 0)
        #expect(store.entries.map(\.record.recordID) == [4, 3, 2, 1])
    }

    @Test("Background flushes pending live rows while stop cancels and discards a pending batch")
    func backgroundFlushesAndStopDiscardsPendingBatch() async {
        let fakeLogs = FakeLogService(
            response: .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 1)],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let firstChannel = fakeLogs.enqueueTailChannel()
        let secondChannel = fakeLogs.enqueueTailChannel()
        let nonCancellableGate = AsyncTestGate()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            liveBatchInterval: .milliseconds(50),
            liveBatchSleep: { _ in await nonCancellableGate.wait() },
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.stop() }

        store.handleScenePhaseChange(.active)
        store.onAppear()
        await firstChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.entries.count == 1 }

        firstChannel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 2))
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 1 }

        store.handleScenePhaseChange(.background)
        await firstChannel.waitUntilTerminated()
        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.entries.map(\.record.recordID) == [2, 1])

        store.handleScenePhaseChange(.active)
        await secondChannel.waitUntilConnected()
        secondChannel.yield(LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 3))
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 1 }

        store.stop()
        await nonCancellableGate.open()
        try? await Task.sleep(for: .milliseconds(20))

        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.entries.map(\.record.recordID) == [2, 1])
    }

    @Test("Filter reload discards staged pending live batch so stale records never leak into new session")
    func filterReloadDiscardsPendingLiveBatch() async {
        let fakeLogs = FakeLogService()
        fakeLogs.enqueueResponse(.success(LogPage(logs: [], nextCursor: nil, hasMore: false)))
        fakeLogs.enqueueResponse(
            .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 99, offsetSeconds: 99, body: "new-filter-row")],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let oldChannel = fakeLogs.enqueueTailChannel()
        let newChannel = fakeLogs.enqueueTailChannel()
        let batchGate = ControllableBatchGate()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            liveBatchInterval: .milliseconds(50),
            liveBatchSleep: { duration in try await batchGate.sleep(for: duration) },
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(200) }
        )
        defer { store.stop() }

        store.start()
        await oldChannel.waitUntilConnected()

        oldChannel.yield(LogTailTestSupport.makeRecord(id: 50, offsetSeconds: 50, body: "stale-old-filter"))
        await LogTailTestSupport.waitUntil { store.pendingLiveBatchCount == 1 }

        store.toggleLevel(.error)
        await newChannel.waitUntilConnected()
        await batchGate.releaseNext()
        await LogTailTestSupport.waitUntil { store.entries.map(\.record.recordID) == [99] }

        #expect(store.pendingLiveBatchCount == 0)
        #expect(store.entries.map(\.record.body) == ["new-filter-row"])
    }
}
