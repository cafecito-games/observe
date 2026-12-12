// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("LogTailStore App Lifecycle")
@MainActor
struct LogTailStoreLifecycleTests {
    private static let initialFilter = LogFilterState(
        timeRange: .last15Minutes,
        queryText: "checkout failed",
        selectedLevels: [.error],
        service: "checkout-api",
        environment: "production",
        attributes: ["region": "eu"]
    )

    @Test("Background and foreground resume one quiet tail while preserving live session state")
    func resumesQuietTailAfterForegroundWithoutResettingSession() async throws {
        let initial = [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10, body: "initial-row")]
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: initial, nextCursor: "cur-page-2", hasMore: true))
        )
        let initialChannel = fakeLogs.enqueueTailChannel()
        let foregroundChannel = fakeLogs.enqueueTailChannel()
        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: Self.initialFilter,
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.onDisappear() }

        store.handleScenePhaseChange(.active)
        store.onAppear()
        await initialChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.records.map(\.recordID) == [1] }

        let row1ID = try #require(store.entries.first { $0.record.recordID == 1 }?.id)
        store.toggleExpanded(recordID: row1ID)
        store.pause()
        initialChannel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 20, body: "while-paused"))
        await LogTailTestSupport.waitUntil { store.pendingBufferedCount == 1 }

        store.handleScenePhaseChange(.background)
        await initialChannel.waitUntilTerminated()

        #expect(fakeLogs.tailLogsCallCount == 1)
        #expect(fakeLogs.activeTailConnectionCount == 0)
        #expect(store.streamState == .stopped)
        #expect(store.records.map(\.recordID) == [1])
        #expect(store.pendingBufferedRecords.map(\.recordID) == [2])
        #expect(store.filter == Self.initialFilter)
        #expect(store.isPaused)
        #expect(store.isExpanded(recordID: row1ID))
        #expect(store.hasMoreHistory)

        store.handleScenePhaseChange(.active)
        await foregroundChannel.waitUntilConnected()

        #expect(fakeLogs.tailLogsCallCount == 2)
        #expect(fakeLogs.activeTailConnectionCount == 1)
        #expect(store.streamState == .connected)
        #expect(store.records.map(\.recordID) == [1])
        #expect(store.pendingBufferedRecords.map(\.recordID) == [2])
        #expect(store.isPaused)
        #expect(store.isExpanded(recordID: row1ID))

        store.handleScenePhaseChange(.active)
        store.onAppear()
        await Task.yield()

        #expect(fakeLogs.tailLogsCallCount == 2)
        #expect(fakeLogs.activeTailConnectionCount == 1)
    }

    @Test("Background cancels a pending reconnect delay and foreground retries immediately")
    func cancelsReconnectBackoffAcrossBackgroundAndForeground() async {
        let fakeLogs = FakeLogService()
        let initialChannel = fakeLogs.enqueueTailChannel()
        let foregroundChannel = fakeLogs.enqueueTailChannel()
        let recordedDelays = LockedDelayRecorder()
        let recordedCancellations = LockedDelayRecorder()
        let store = LogTailStore(
            logService: fakeLogs,
            reconnectPolicy: LogTailReconnectPolicy(baseDelay: 60, maxDelay: 60, jitterFactor: 0),
            sleep: { duration in
                _ = recordedDelays.record(duration)
                do {
                    try await Task.sleep(for: duration)
                } catch {
                    _ = recordedCancellations.record(duration)
                    throw error
                }
            },
            randomUnit: { 0.5 }
        )
        defer { store.onDisappear() }

        store.handleScenePhaseChange(.active)
        store.onAppear()
        await initialChannel.waitUntilConnected()
        initialChannel.fail(ObserveError.unreachable(message: "connection lost"))
        await LogTailTestSupport.waitUntil { !recordedDelays.delays.isEmpty }

        store.handleScenePhaseChange(.background)
        await LogTailTestSupport.waitUntil { !recordedCancellations.delays.isEmpty }

        #expect(recordedDelays.delays == [.seconds(60)])
        #expect(recordedCancellations.delays == [.seconds(60)])
        #expect(fakeLogs.tailLogsCallCount == 1)
        #expect(store.streamState == .stopped)

        store.handleScenePhaseChange(.active)
        await foregroundChannel.waitUntilConnected()

        #expect(fakeLogs.tailLogsCallCount == 2)
        #expect(store.streamState == .connected)
    }

    @Test("Hidden and historical log sessions do not start a foreground tail")
    func foregroundDoesNotTailWhenHiddenOrHistorical() async {
        let hiddenLogs = FakeLogService()
        let hiddenStore = LogTailStore(logService: hiddenLogs)
        defer { hiddenStore.onDisappear() }

        hiddenStore.handleScenePhaseChange(.active)
        await Task.yield()
        #expect(hiddenLogs.fetchLogsCallCount == 0)
        #expect(hiddenLogs.tailLogsCallCount == 0)

        let historicalLogs = FakeLogService()
        let historicalStore = LogTailStore(
            logService: historicalLogs,
            initialFilter: LogFilterState(
                timeRange: .absolute(
                    from: LogTailTestSupport.baseTimestamp.addingTimeInterval(-3_600),
                    to: LogTailTestSupport.baseTimestamp.addingTimeInterval(-1_800)
                )
            ),
            now: { LogTailTestSupport.baseTimestamp }
        )
        defer { historicalStore.onDisappear() }

        historicalStore.handleScenePhaseChange(.background)
        historicalStore.onAppear()
        #expect(historicalLogs.fetchLogsCallCount == 0)

        historicalStore.handleScenePhaseChange(.active)
        await LogTailTestSupport.waitUntil { historicalStore.loadState.isLoaded }

        #expect(historicalLogs.fetchLogsCallCount == 1)
        #expect(historicalLogs.tailLogsCallCount == 0)
        #expect(historicalStore.streamState == .stopped)
    }
}
