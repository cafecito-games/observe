// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

internal enum LogTailTestSupport {
    static let baseTimestamp = Date(timeIntervalSince1970: 1_765_207_500)

    static func makeRecord(
        id: Int64,
        offsetSeconds: TimeInterval,
        level: LogLevel = .error,
        service: String = "checkout-api",
        body: String? = nil,
        traceID: String? = nil,
        attributes: [String: JSONValue] = [:]
    ) -> LogRecord {
        LogRecord(
            recordID: id,
            timestamp: baseTimestamp.addingTimeInterval(offsetSeconds),
            projectID: "1",
            level: level,
            service: service,
            serverID: "lhr-api-3",
            environment: "production",
            release: "v2.18.0",
            traceID: traceID,
            body: body ?? "log-\(id)",
            attributes: attributes
        )
    }

    @MainActor
    static func waitUntil(
        timeoutIterations: Int = 200,
        _ condition: @MainActor () -> Bool
    ) async {
        for _ in 0..<timeoutIterations {
            if condition() {
                return
            }
            await Task.yield()
            try? await Task.sleep(for: .milliseconds(5))
        }
    }
}

internal final class LockedDelayRecorder: Sendable {
    private let lock = NSLock()
    private nonisolated(unsafe) var storage: [Duration] = []

    func record(_ duration: Duration) -> Int {
        lock.withLock {
            storage.append(duration)
            return storage.count
        }
    }

    var delays: [Duration] {
        lock.withLock { storage }
    }
}

internal actor AsyncTestGate {
    private var isOpen = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    func open() {
        isOpen = true
        let pending = waiters
        waiters.removeAll()
        for waiter in pending {
            waiter.resume()
        }
    }

    func wait() async {
        if isOpen {
            return
        }
        await withCheckedContinuation { continuation in
            waiters.append(continuation)
        }
    }
}

@Suite("LogTailStore Streaming and Resilience")
@MainActor
struct LogTailStoreTests {
    @Test("Loads initial page, streams live records, and evicts oldest entries when buffer is full")
    func enforcesBoundedBufferAndEvictsOldest() async throws {
        let initialRecords = [
            LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 30, body: "initial-3"),
            LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 20, body: "initial-2"),
            LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10, body: "initial-1"),
        ]
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: initialRecords, nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 4,
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.records.count == 3 }

        let row1ID = try #require(store.entries.first { $0.record.recordID == 1 }?.id)
        store.toggleExpanded(recordID: row1ID)
        #expect(store.isExpanded(recordID: row1ID))

        tailChannel.yield(LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 30, body: "initial-3"))
        tailChannel.yield(LogTailTestSupport.makeRecord(id: 4, offsetSeconds: 40, body: "live-4"))
        tailChannel.yield(LogTailTestSupport.makeRecord(id: 5, offsetSeconds: 50, body: "live-5"))
        tailChannel.yield(LogTailTestSupport.makeRecord(id: 6, offsetSeconds: 60, body: "live-6"))

        await LogTailTestSupport.waitUntil { store.records.first?.recordID == 6 }

        #expect(store.records.map(\.recordID) == [6, 5, 4, 3])
        #expect(!store.isExpanded(recordID: row1ID))
        #expect(store.streamState == .connected)
    }

    @Test("Preserves distinct ID-less live SSE records sharing timestamp and body without colliding")
    func preservesDistinctIDLessLiveRecordsWithSameFallbackFields() async {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let tailChannel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.stop() }

        store.start()
        await tailChannel.waitUntilConnected()

        let firstLive = LogRecord(
            recordID: nil,
            timestamp: LogTailTestSupport.baseTimestamp,
            projectID: "1",
            level: .error,
            service: "checkout-api",
            serverID: "lhr-api-1",
            spanID: "span-same",
            body: "checkout: submit failed",
            attributes: ["order": .string("ord_1")]
        )
        let secondLive = LogRecord(
            recordID: nil,
            timestamp: LogTailTestSupport.baseTimestamp,
            projectID: "1",
            level: .error,
            service: "checkout-api",
            serverID: "lhr-api-2",
            spanID: "span-same",
            body: "checkout: submit failed",
            attributes: ["order": .string("ord_2")]
        )

        #expect(firstLive.id == secondLive.id)
        tailChannel.yield(firstLive)
        tailChannel.yield(secondLive)

        await LogTailTestSupport.waitUntil { store.entries.count == 2 }

        #expect(store.entries.count == 2)
        #expect(store.entries[0].id != store.entries[1].id)
        #expect(store.entries.map { $0.record.attributes["order"]?.stringValue } == ["ord_2", "ord_1"])

        store.toggleExpanded(recordID: store.entries[0].id)
        #expect(store.isExpanded(recordID: store.entries[0].id))
        #expect(!store.isExpanded(recordID: store.entries[1].id))
    }

    @Test("Reconnects with exponential backoff after transient drop while retaining all existing rows")
    func reconnectsWithBackoffRetainingRows() async {
        let initial = [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10, body: "initial-row")]
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: initial, nextCursor: nil, hasMore: false))
        )
        let attempt1Channel = fakeLogs.enqueueTailChannel()
        let attempt2Channel = fakeLogs.enqueueTailChannel()
        let attempt3Channel = fakeLogs.enqueueTailChannel()

        let recordedDelays = LockedDelayRecorder()
        let sleepGate1 = AsyncTestGate()
        let sleepGate2 = AsyncTestGate()

        let store = LogTailStore(
            logService: fakeLogs,
            reconnectPolicy: LogTailReconnectPolicy(baseDelay: 1.0, maxDelay: 8.0, jitterFactor: 0.0),
            sleep: { duration in
                let callIndex = recordedDelays.record(duration)
                if callIndex == 1 {
                    await sleepGate1.wait()
                } else if callIndex == 2 {
                    await sleepGate2.wait()
                }
            },
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) },
            randomUnit: { 0.5 }
        )
        defer { store.stop() }

        store.start()
        await attempt1Channel.waitUntilConnected()
        attempt1Channel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 20, body: "before-drop"))
        await LogTailTestSupport.waitUntil { store.records.map(\.recordID) == [2, 1] }

        attempt1Channel.fail(ObserveError.unreachable(message: "connection lost"))
        await LogTailTestSupport.waitUntil { store.streamState == .reconnecting(attempt: 1, nextRetryDelay: 1.0) }
        #expect(store.records.map(\.recordID) == [2, 1])
        #expect(store.isReconnecting)

        await sleepGate1.open()
        await attempt2Channel.waitUntilConnected()
        #expect(store.streamState == .connected)
        #expect(!store.isReconnecting)
        attempt2Channel.finish()
        await LogTailTestSupport.waitUntil { store.streamState == .reconnecting(attempt: 2, nextRetryDelay: 2.0) }
        #expect(store.records.map(\.recordID) == [2, 1])

        await sleepGate2.open()
        await attempt3Channel.waitUntilConnected()
        attempt3Channel.yield(LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 30, body: "after-reconnect"))
        await LogTailTestSupport.waitUntil { store.records.map(\.recordID) == [3, 2, 1] }

        #expect(store.streamState == .connected)
        #expect(!store.isReconnecting)
        #expect(recordedDelays.delays == [.seconds(1.0), .seconds(2.0)])
    }

    @Test("Non-retryable errors fail immediately without reconnecting and trigger re-enrollment when required")
    func doesNotReconnectOnNonRetryableErrors() async {
        let nonRetryableCases: [(ObserveError, Bool)] = [
            (.fingerprintMismatch(expected: "sha256:aaa", actual: "sha256:bbb"), true),
            (.unauthorized(statusCode: 401, message: "revoked"), true),
            (.badRequest(statusCode: 400, message: "invalid attr"), false),
        ]

        for (terminalError, expectsReenrollment) in nonRetryableCases {
            let fakeLogs = FakeLogService(
                response: .success(
                    LogPage(
                        logs: [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10)],
                        nextCursor: nil,
                        hasMore: false
                    )
                )
            )
            let channel = fakeLogs.enqueueTailChannel()
            let recordedDelays = LockedDelayRecorder()
            var reenrollmentErrors: [ObserveError] = []

            let store = LogTailStore(
                logService: fakeLogs,
                sleep: { duration in _ = recordedDelays.record(duration) },
                now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(60) },
                onReenrollmentRequired: { error in reenrollmentErrors.append(error) }
            )
            defer { store.stop() }

            store.start()
            await channel.waitUntilConnected()
            await LogTailTestSupport.waitUntil { store.records.count == 1 }

            channel.fail(terminalError)
            await LogTailTestSupport.waitUntil { store.streamState == .failed(terminalError) }

            #expect(fakeLogs.tailLogsCallCount == 1)
            #expect(recordedDelays.delays.isEmpty)
            #expect(store.records.map(\.recordID) == [1])
            #expect(reenrollmentErrors == (expectsReenrollment ? [terminalError] : []))
        }
    }

    @Test("Pause buffers incoming records without disconnecting SSE, and resume / jump-to-live deliver them")
    func pauseBuffersWithoutDisconnectingAndResumeDeliversInterval() async {
        let fakeLogs = FakeLogService(
            response: .success(
                LogPage(
                    logs: [LogTailTestSupport.makeRecord(id: 1, offsetSeconds: 10)],
                    nextCursor: nil,
                    hasMore: false
                )
            )
        )
        let channel = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            maxBufferCount: 10,
            now: { LogTailTestSupport.baseTimestamp.addingTimeInterval(100) }
        )
        defer { store.stop() }

        store.start()
        await channel.waitUntilConnected()
        await LogTailTestSupport.waitUntil { store.records.map(\.recordID) == [1] }

        store.pause()
        #expect(store.isPaused)
        #expect(store.shouldShowJumpToLive)

        channel.yield(LogTailTestSupport.makeRecord(id: 2, offsetSeconds: 20, body: "during-pause-2"))
        channel.yield(LogTailTestSupport.makeRecord(id: 3, offsetSeconds: 30, body: "during-pause-3"))
        await LogTailTestSupport.waitUntil { store.pendingBufferedCount == 2 }

        #expect(store.records.map(\.recordID) == [1])
        #expect(fakeLogs.tailLogsCallCount == 1)
        #expect(fakeLogs.activeTailConnectionCount == 1)
        #expect(fakeLogs.cancelledTailCount == 0)
        #expect(!channel.isTerminated)

        store.setScrolledAwayFromLive(true)
        let tokenBefore = store.scrollToLiveToken
        store.jumpToLive()

        #expect(!store.isPaused)
        #expect(!store.isScrolledAwayFromLive)
        #expect(store.pendingBufferedCount == 0)
        #expect(store.scrollToLiveToken == tokenBefore + 1)
        #expect(store.records.map(\.recordID) == [3, 2, 1])

        channel.yield(LogTailTestSupport.makeRecord(id: 4, offsetSeconds: 40, body: "after-resume-4"))
        await LogTailTestSupport.waitUntil { store.records.first?.recordID == 4 }
        #expect(store.records.map(\.recordID) == [4, 3, 2, 1])
        #expect(fakeLogs.tailLogsCallCount == 1)
    }
}
