// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Deterministic, cancellation-aware suspension gate used by fake services so tests can hold
/// requests in flight while asserting loading states and cancellation behavior without real timers.
public final class FakeSuspensionGate: Sendable {
    private enum WaiterSlot: Sendable {
        case pending
        case earlyCancelled
        case earlyReleased
        case waiting(CheckedContinuation<Void, any Error>)
    }

    private struct ArrivalObserver: Sendable {
        let targetCount: Int
        let continuation: CheckedContinuation<Void, Never>
    }

    private struct AttachOutcome: Sendable {
        let result: Result<Void, ObserveError>?
        let readyObservers: [CheckedContinuation<Void, Never>]
    }

    private struct State: Sendable {
        var isOpen: Bool
        var waiterOrder: [UUID] = []
        var waiters: [UUID: WaiterSlot] = [:]
        var totalArrivals: Int = 0
        var arrivalObservers: [ArrivalObserver] = []
    }

    private let state: OSAllocatedUnfairLock<State>

    /// Creates a gate that starts closed by default (callers suspend until released or opened).
    public init(initiallyOpen: Bool = false) {
        self.state = OSAllocatedUnfairLock(initialState: State(isOpen: initiallyOpen))
    }

    /// Whether the gate currently lets callers pass without suspending.
    public var isOpen: Bool {
        state.withLock { $0.isOpen }
    }

    /// Number of callers currently suspended at this gate.
    public var waitingCount: Int {
        state.withLock { state in
            state.waiters.values.reduce(into: 0) { count, slot in
                if case .waiting = slot {
                    count += 1
                }
            }
        }
    }

    /// Cumulative number of callers that have reached this gate since creation or last reset.
    public var totalArrivals: Int {
        state.withLock { $0.totalArrivals }
    }

    /// Suspends the current task until the gate is released/opened or the task is cancelled.
    ///
    /// Cancellation immediately resumes with ``ObserveError/cancelled``.
    public func wait() async throws {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        let waiterID = UUID()
        let immediatePass = state.withLock { state -> Bool in
            if state.isOpen {
                state.totalArrivals += 1
                return true
            }
            state.waiters[waiterID] = .pending
            state.waiterOrder.append(waiterID)
            return false
        }

        if immediatePass {
            notifyArrivalObservers()
            return
        }

        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                self.attachWaiter(waiterID: waiterID, continuation: continuation)
            }
        } onCancel: {
            self.cancelWaiter(waiterID: waiterID)
        }
    }

    /// Suspends until at least `count` total callers have arrived at this gate.
    public func waitUntilArrivals(atLeast count: Int = 1) async {
        let alreadySatisfied = state.withLock { $0.totalArrivals >= count }
        if alreadySatisfied {
            return
        }
        await withCheckedContinuation { continuation in
            let satisfied = state.withLock { state -> Bool in
                if state.totalArrivals >= count {
                    return true
                }
                state.arrivalObservers.append(
                    ArrivalObserver(targetCount: count, continuation: continuation)
                )
                return false
            }
            if satisfied {
                continuation.resume()
            }
        }
    }

    /// Resumes the oldest currently suspended caller without opening the gate for future callers.
    public func releaseNext() {
        let continuation = state.withLock { state -> CheckedContinuation<Void, any Error>? in
            while !state.waiterOrder.isEmpty {
                let nextID = state.waiterOrder.removeFirst()
                guard let slot = state.waiters[nextID] else {
                    continue
                }
                switch slot {
                case .waiting(let continuation):
                    state.waiters.removeValue(forKey: nextID)
                    return continuation
                case .pending:
                    state.waiters[nextID] = .earlyReleased
                    return nil
                case .earlyCancelled, .earlyReleased:
                    continue
                }
            }
            return nil
        }
        continuation?.resume()
    }

    /// Resumes all currently suspended callers while keeping the gate closed for subsequent callers.
    public func releaseAll() {
        let continuations = state.withLock { state in
            drainAllWaiters(in: &state)
        }
        for continuation in continuations {
            continuation.resume()
        }
    }

    /// Opens the gate and releases all currently suspended callers; subsequent calls pass immediately.
    public func open() {
        let continuations = state.withLock { state -> [CheckedContinuation<Void, any Error>] in
            state.isOpen = true
            return drainAllWaiters(in: &state)
        }
        for continuation in continuations {
            continuation.resume()
        }
    }

    /// Closes the gate so future callers suspend until released or opened again.
    public func close() {
        state.withLock { state in
            state.isOpen = false
        }
    }

    private func attachWaiter(
        waiterID: UUID,
        continuation: CheckedContinuation<Void, any Error>
    ) {
        let outcome = state.withLock { state -> AttachOutcome in
            switch state.waiters[waiterID] {
            case .earlyCancelled:
                state.waiters.removeValue(forKey: waiterID)
                state.waiterOrder.removeAll { $0 == waiterID }
                state.totalArrivals += 1
                return AttachOutcome(
                    result: .failure(.cancelled), readyObservers: drainReadyArrivalObservers(in: &state))
            case .earlyReleased:
                state.waiters.removeValue(forKey: waiterID)
                state.waiterOrder.removeAll { $0 == waiterID }
                state.totalArrivals += 1
                return AttachOutcome(result: .success(()), readyObservers: drainReadyArrivalObservers(in: &state))
            case .pending, .none:
                state.totalArrivals += 1
                let observers = drainReadyArrivalObservers(in: &state)
                if state.isOpen {
                    state.waiters.removeValue(forKey: waiterID)
                    state.waiterOrder.removeAll { $0 == waiterID }
                    return AttachOutcome(result: .success(()), readyObservers: observers)
                }
                state.waiters[waiterID] = .waiting(continuation)
                return AttachOutcome(result: nil, readyObservers: observers)
            case .waiting:
                return AttachOutcome(result: nil, readyObservers: [])
            }
        }
        for observer in outcome.readyObservers {
            observer.resume()
        }
        if let result = outcome.result {
            continuation.resume(with: result)
        }
    }

    private func cancelWaiter(waiterID: UUID) {
        let continuation = state.withLock { state -> CheckedContinuation<Void, any Error>? in
            guard let slot = state.waiters[waiterID] else {
                return nil
            }
            switch slot {
            case .pending:
                state.waiters[waiterID] = .earlyCancelled
                state.waiterOrder.removeAll { $0 == waiterID }
                return nil
            case .earlyCancelled, .earlyReleased:
                return nil
            case .waiting(let continuation):
                state.waiters.removeValue(forKey: waiterID)
                state.waiterOrder.removeAll { $0 == waiterID }
                return continuation
            }
        }
        continuation?.resume(throwing: ObserveError.cancelled)
    }

    private func drainAllWaiters(in state: inout State) -> [CheckedContinuation<Void, any Error>] {
        var resolved: [CheckedContinuation<Void, any Error>] = []
        for waiterID in state.waiterOrder {
            guard let slot = state.waiters[waiterID] else {
                continue
            }
            switch slot {
            case .waiting(let continuation):
                state.waiters.removeValue(forKey: waiterID)
                resolved.append(continuation)
            case .pending:
                state.waiters[waiterID] = .earlyReleased
            case .earlyCancelled, .earlyReleased:
                break
            }
        }
        state.waiterOrder.removeAll()
        return resolved
    }

    private func notifyArrivalObservers() {
        let readyObservers = state.withLock { state in
            drainReadyArrivalObservers(in: &state)
        }
        for continuation in readyObservers {
            continuation.resume()
        }
    }

    private func drainReadyArrivalObservers(in state: inout State) -> [CheckedContinuation<Void, Never>] {
        var ready: [CheckedContinuation<Void, Never>] = []
        var remaining: [ArrivalObserver] = []
        for observer in state.arrivalObservers {
            if state.totalArrivals >= observer.targetCount {
                ready.append(observer.continuation)
            } else {
                remaining.append(observer)
            }
        }
        state.arrivalObservers = remaining
        return ready
    }
}
