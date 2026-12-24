// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

private final class ManualClock: Sendable {
    private let currentDate: LockedValue<Date>

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_000_000)) {
        self.currentDate = LockedValue(initial)
    }

    var now: Date {
        currentDate.withLock { $0 }
    }

    func advance(by seconds: TimeInterval) {
        currentDate.withLock { $0 = $0.addingTimeInterval(seconds) }
    }
}

private final class AtomicCounter: Sendable {
    private let storage = LockedValue(0)

    @discardableResult
    func increment() -> Int {
        storage.withLock { value in
            value += 1
            return value
        }
    }

    var value: Int {
        storage.withLock { $0 }
    }
}

@Suite("CoalescingTTLCache")
struct CoalescingTTLCacheTests {
    @Test("Cached reads inside TTL perform zero fetches and expired reads refetch")
    func ttlHitAndExpiryRefetch() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, Int>(ttl: 30, now: { clock.now })
        let fetchCount = AtomicCounter()

        let first = try await cache.value(for: "alerts") {
            fetchCount.increment()
        }
        #expect(first == 1)
        #expect(fetchCount.value == 1)
        #expect(cache.cachedCount == 1)

        // Advance inside TTL (29.9s < 30s) -> cache hit, zero fetches.
        clock.advance(by: 29.9)
        let second = try await cache.value(for: "alerts") {
            fetchCount.increment()
        }
        #expect(second == 1)
        #expect(fetchCount.value == 1)

        // Advance to exact expiration boundary (30.0s >= 30s) -> cache miss, refetches.
        clock.advance(by: 0.1)
        let third = try await cache.value(for: "alerts") {
            fetchCount.increment()
        }
        #expect(third == 2)
        #expect(fetchCount.value == 2)
    }

    @Test("TTL property can be updated at runtime and zero disables caching while preserving coalescing")
    func configurableTTLProperty() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, Int>(ttl: 0, now: { clock.now })
        let fetchCount = AtomicCounter()

        let first = try await cache.value(for: "probe") { fetchCount.increment() }
        let second = try await cache.value(for: "probe") { fetchCount.increment() }
        #expect(first == 1)
        #expect(second == 2)
        #expect(cache.cachedCount == 0)

        cache.ttl = 60
        #expect(cache.ttl == 60)

        let third = try await cache.value(for: "probe") { fetchCount.increment() }
        let fourth = try await cache.value(for: "probe") { fetchCount.increment() }
        #expect(third == 3)
        #expect(fourth == 3)
        #expect(fetchCount.value == 3)
    }

    @Test("Failed fetches are never cached so subsequent callers retry")
    func failedFetchIsNotCached() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 60, now: { clock.now })
        let attempts = AtomicCounter()

        await #expect(throws: ObserveError.serverError(statusCode: 503, message: "unavailable")) {
            _ = try await cache.value(for: "key") {
                _ = attempts.increment()
                throw ObserveError.serverError(statusCode: 503, message: "unavailable")
            }
        }
        #expect(attempts.value == 1)
        #expect(cache.cachedCount == 0)

        let recovered = try await cache.value(for: "key") {
            _ = attempts.increment()
            return "recovered"
        }
        #expect(recovered == "recovered")
        #expect(attempts.value == 2)
    }

    @Test("Concurrent identical requests share one underlying fetch")
    func concurrentIdenticalRequestsCoalesce() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 60, now: { clock.now })
        let gate = FakeSuspensionGate()
        let fetchCount = AtomicCounter()

        let taskOne = Task {
            try await cache.value(for: "window-1h") {
                _ = fetchCount.increment()
                try await gate.wait()
                return "shared-payload"
            }
        }
        let taskTwo = Task {
            try await cache.value(for: "window-1h") {
                _ = fetchCount.increment()
                try await gate.wait()
                return "shared-payload"
            }
        }
        let taskThree = Task {
            try await cache.value(for: "window-1h") {
                _ = fetchCount.increment()
                try await gate.wait()
                return "shared-payload"
            }
        }

        await gate.waitUntilArrivals(atLeast: 1)
        try await Task.sleep(for: .milliseconds(20))
        #expect(fetchCount.value == 1)

        gate.releaseAll()

        let results = try await [taskOne.value, taskTwo.value, taskThree.value]
        #expect(results == ["shared-payload", "shared-payload", "shared-payload"])
        #expect(fetchCount.value == 1)
    }

    @Test("Cancelling one concurrent caller does not cancel the other caller's shared fetch")
    func partialCancellationPreservesOtherCaller() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 60, now: { clock.now })
        let gate = FakeSuspensionGate()
        let fetchCount = AtomicCounter()
        let underlyingCancelled = LockedValue(false)

        let firstCaller = Task {
            try await cache.value(for: "shared-key") {
                _ = fetchCount.increment()
                do {
                    try await gate.wait()
                } catch {
                    underlyingCancelled.withLock { $0 = true }
                    throw error
                }
                return "live-result"
            }
        }

        await gate.waitUntilArrivals(atLeast: 1)

        let secondCaller = Task {
            try await cache.value(for: "shared-key") {
                _ = fetchCount.increment()
                return "unexpected-second-fetch"
            }
        }
        try await Task.sleep(for: .milliseconds(20))
        #expect(fetchCount.value == 1)

        firstCaller.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await firstCaller.value
        }

        #expect(underlyingCancelled.withLock { $0 } == false)

        gate.releaseAll()
        let secondResult = try await secondCaller.value
        #expect(secondResult == "live-result")
        #expect(fetchCount.value == 1)
        #expect(underlyingCancelled.withLock { $0 } == false)
    }

    @Test("Cancelling all concurrent callers cancels the shared underlying fetch")
    func cancellingAllCallersCancelsUnderlyingFetch() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 60, now: { clock.now })
        let gate = FakeSuspensionGate()
        let cancelledSignal = FakeSuspensionGate()

        let callerOne = Task {
            try await cache.value(for: "all-cancel") {
                do {
                    try await gate.wait()
                    return "never"
                } catch {
                    cancelledSignal.open()
                    throw error
                }
            }
        }

        await gate.waitUntilArrivals(atLeast: 1)

        let callerTwo = Task {
            try await cache.value(for: "all-cancel") {
                "never-2"
            }
        }
        try await Task.sleep(for: .milliseconds(20))

        callerOne.cancel()
        callerTwo.cancel()

        await #expect(throws: ObserveError.cancelled) {
            _ = try await callerOne.value
        }
        await #expect(throws: ObserveError.cancelled) {
            _ = try await callerTwo.value
        }

        try await cancelledSignal.wait()
        #expect(cache.cachedCount == 0)
    }

    @Test("Invalidating while a fetch is in flight prevents stale caching without hanging waiters")
    func invalidateDuringInFlightPreventsStaleCacheWrite() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 60, now: { clock.now })
        let gate = FakeSuspensionGate()
        let fetchCount = AtomicCounter()

        let inFlightCaller = Task {
            try await cache.value(for: "key") {
                let callNumber = fetchCount.increment()
                try await gate.wait()
                return "version-\(callNumber)"
            }
        }

        await gate.waitUntilArrivals(atLeast: 1)
        cache.invalidateAll()

        let freshResult = try await cache.value(for: "key") {
            let callNumber = fetchCount.increment()
            return "version-\(callNumber)"
        }
        #expect(freshResult == "version-2")
        #expect(fetchCount.value == 2)

        // Release older request: its caller finishes cleanly without overwriting the fresh entry.
        gate.releaseAll()
        let staleCallerResult = try await inFlightCaller.value
        #expect(staleCallerResult == "version-1")

        let cachedAfterward = try await cache.value(for: "key") {
            "unexpected-\(fetchCount.increment())"
        }
        #expect(cachedAfterward == "version-2")
        #expect(fetchCount.value == 2)
    }

    @Test("Expired entries for other keys are pruned on subsequent lookups instead of leaking")
    func expiredEntriesForOtherKeysArePruned() async throws {
        let clock = ManualClock()
        let cache = CoalescingTTLCache<String, String>(ttl: 30, now: { clock.now })

        _ = try await cache.value(for: "trace-1") { "payload-1" }
        _ = try await cache.value(for: "trace-2") { "payload-2" }
        #expect(cache.rawStoredEntryCount == 2)

        // Advance past TTL and fetch a completely different key.
        clock.advance(by: 31)
        _ = try await cache.value(for: "trace-3") { "payload-3" }

        // Prior expired keys must have been swept out of internal storage.
        #expect(cache.rawStoredEntryCount == 1)
        #expect(cache.cachedCount == 1)
    }
}
