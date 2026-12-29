// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import os

/// Deterministic, cancellation-aware sleeper for `LogTailStore` reconnect and lifecycle tests.
///
/// Suspends on ``FakeSuspensionGate`` instead of real wall-clock `Task.sleep`, so pending
/// reconnect delays never expire prematurely under heavy parallel CI load.
internal final class LogTailSleepController: Sendable {
    private struct CountObserver: Sendable {
        let targetCount: Int
        let continuation: CheckedContinuation<Void, Never>
    }

    private struct State: Sendable {
        var recordedDurations: [Duration] = []
        var cancelledDurations: [Duration] = []
        var cancellationObservers: [CountObserver] = []
    }

    private let state = OSAllocatedUnfairLock(initialState: State())
    private let gate = FakeSuspensionGate()

    var durations: [Duration] {
        state.withLock { $0.recordedDurations }
    }

    var cancelledDurations: [Duration] {
        state.withLock { $0.cancelledDurations }
    }

    func sleep(_ duration: Duration) async throws {
        state.withLock { current in
            current.recordedDurations.append(duration)
        }
        do {
            try await gate.wait()
        } catch {
            recordCancellation(duration)
            if error as? ObserveError == .cancelled {
                throw CancellationError()
            }
            throw error
        }
    }

    func waitUntilSleeps(atLeast count: Int = 1) async {
        await gate.waitUntilArrivals(atLeast: count)
    }

    func waitUntilCancellations(atLeast count: Int = 1) async {
        let alreadySatisfied = state.withLock { $0.cancelledDurations.count >= count }
        if alreadySatisfied {
            return
        }
        await withCheckedContinuation { continuation in
            let satisfied = state.withLock { current -> Bool in
                if current.cancelledDurations.count >= count {
                    return true
                }
                current.cancellationObservers.append(
                    CountObserver(targetCount: count, continuation: continuation)
                )
                return false
            }
            if satisfied {
                continuation.resume()
            }
        }
    }

    func releaseNext() {
        gate.releaseNext()
    }

    private func recordCancellation(_ duration: Duration) {
        let readyObservers = state.withLock { current -> [CheckedContinuation<Void, Never>] in
            current.cancelledDurations.append(duration)
            var ready: [CheckedContinuation<Void, Never>] = []
            var remaining: [CountObserver] = []
            for observer in current.cancellationObservers {
                if current.cancelledDurations.count >= observer.targetCount {
                    ready.append(observer.continuation)
                } else {
                    remaining.append(observer)
                }
            }
            current.cancellationObservers = remaining
            return ready
        }
        for observer in readyObservers {
            observer.resume()
        }
    }
}

/// Deterministic, thread-safe test clock for `LogTailStore` tests.
internal final class LogTailTestClock: Sendable {
    private let current: OSAllocatedUnfairLock<Date>

    internal init(initial: Date) {
        self.current = OSAllocatedUnfairLock(initialState: initial)
    }

    internal var now: Date {
        current.withLock { $0 }
    }

    internal func advance(by interval: TimeInterval) {
        current.withLock { $0 = $0.addingTimeInterval(interval) }
    }
}
