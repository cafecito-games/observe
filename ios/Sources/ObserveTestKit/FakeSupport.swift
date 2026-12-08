// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Configured response outcome for a hand-written fake service endpoint.
public enum FakeResponse<Value: Sendable>: Sendable {
    case success(Value)
    case failure(ObserveError)
}

/// Deterministic, cancellation-aware suspension gate used by fake services so tests can hold
/// requests in flight while asserting loading states and cancellation behavior without real timers.
public final class FakeSuspensionGate: Sendable {
    private enum WaiterSlot: Sendable {
        case pending
        case earlyCancelled
        case waiting(CheckedContinuation<Void, any Error>)
    }

    private struct ArrivalObserver: Sendable {
        let targetCount: Int
        let continuation: CheckedContinuation<Void, Never>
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
        state.withLock { $0.waiterOrder.count }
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
            state.totalArrivals += 1
            if state.isOpen {
                return true
            }
            state.waiters[waiterID] = .pending
            return false
        }
        notifyArrivalObservers()

        if immediatePass {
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

    private func attachWaiter(
        waiterID: UUID,
        continuation: CheckedContinuation<Void, any Error>
    ) {
        let outcome = state.withLock { state -> Result<Void, ObserveError>? in
            if case .earlyCancelled = state.waiters[waiterID] {
                state.waiters.removeValue(forKey: waiterID)
                return .failure(.cancelled)
            }
            if state.isOpen {
                state.waiters.removeValue(forKey: waiterID)
                return .success(())
            }
            state.waiters[waiterID] = .waiting(continuation)
            state.waiterOrder.append(waiterID)
            return nil
        }
        if let outcome {
            continuation.resume(with: outcome)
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
                return nil
            case .earlyCancelled:
                return nil
            case .waiting(let continuation):
                state.waiters.removeValue(forKey: waiterID)
                state.waiterOrder.removeAll { $0 == waiterID }
                return continuation
            }
        }
        continuation?.resume(throwing: ObserveError.cancelled)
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
                if case .waiting(let continuation) = state.waiters.removeValue(forKey: nextID) {
                    return continuation
                }
            }
            return nil
        }
        continuation?.resume()
    }

    /// Resumes all currently suspended callers while keeping the gate closed for subsequent callers.
    public func releaseAll() {
        let continuations = state.withLock { state -> [CheckedContinuation<Void, any Error>] in
            var resolved: [CheckedContinuation<Void, any Error>] = []
            for waiterID in state.waiterOrder {
                if case .waiting(let continuation) = state.waiters.removeValue(forKey: waiterID) {
                    resolved.append(continuation)
                }
            }
            state.waiterOrder.removeAll()
            return resolved
        }
        for continuation in continuations {
            continuation.resume()
        }
    }

    /// Opens the gate and releases all currently suspended callers; subsequent calls pass immediately.
    public func open() {
        let continuations = state.withLock { state -> [CheckedContinuation<Void, any Error>] in
            state.isOpen = true
            var resolved: [CheckedContinuation<Void, any Error>] = []
            for waiterID in state.waiterOrder {
                if case .waiting(let continuation) = state.waiters.removeValue(forKey: waiterID) {
                    resolved.append(continuation)
                }
            }
            state.waiterOrder.removeAll()
            return resolved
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

    private func notifyArrivalObservers() {
        let readyObservers = state.withLock { state -> [CheckedContinuation<Void, Never>] in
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
        for continuation in readyObservers {
            continuation.resume()
        }
    }
}

/// Controllable latency strategy applied by fake services to test loading and cancellation states.
public enum FakeDelay: Sendable {
    /// Returns immediately without suspending.
    case none
    /// Suspends for a fixed wall-clock `Duration`, mapping cancellation to ``ObserveError/cancelled``.
    case duration(Duration)
    /// Suspends on a deterministic ``FakeSuspensionGate`` until released or cancelled.
    case gate(FakeSuspensionGate)

    /// Executes the configured delay on the current task.
    public func apply() async throws {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }
        switch self {
        case .none:
            return
        case .duration(let duration):
            do {
                try await Task.sleep(for: duration)
            } catch is CancellationError {
                throw ObserveError.cancelled
            }
        case .gate(let gate):
            try await gate.wait()
        }
    }
}

/// Reusable thread-safe stub powering each endpoint on `ObserveTestKit` fake services.
internal final class FakeEndpointStub<Input: Sendable, Output: Sendable>: Sendable {
    internal typealias Handler = @Sendable (Input) async throws -> Output

    private enum Resolution: Sendable {
        case response(FakeResponse<Output>)
        case handler(Handler)
    }

    private struct State: Sendable {
        var defaultResponse: FakeResponse<Output>
        var queuedResponses: [FakeResponse<Output>] = []
        var handler: Handler?
        var delay: FakeDelay = .none
        var recordedInputs: [Input] = []
    }

    private let state: OSAllocatedUnfairLock<State>

    internal init(defaultResponse: FakeResponse<Output>) {
        self.state = OSAllocatedUnfairLock(initialState: State(defaultResponse: defaultResponse))
    }

    internal var recordedInputs: [Input] {
        state.withLock { $0.recordedInputs }
    }

    internal var callCount: Int {
        state.withLock { $0.recordedInputs.count }
    }

    internal func setDefaultResponse(_ response: FakeResponse<Output>) {
        state.withLock { state in
            state.defaultResponse = response
            state.handler = nil
        }
    }

    internal func enqueueResponse(_ response: FakeResponse<Output>) {
        state.withLock { state in
            state.queuedResponses.append(response)
        }
    }

    internal func setHandler(_ handler: Handler?) {
        state.withLock { state in
            state.handler = handler
        }
    }

    internal func setDelay(_ delay: FakeDelay) {
        state.withLock { state in
            state.delay = delay
        }
    }

    internal func resetRecordedCalls() {
        state.withLock { state in
            state.recordedInputs.removeAll()
        }
    }

    internal func execute(_ input: Input, fallbackDelay: FakeDelay) async throws -> Output {
        let effectiveDelay = state.withLock { state -> FakeDelay in
            state.recordedInputs.append(input)
            switch state.delay {
            case .none:
                return fallbackDelay
            case .duration, .gate:
                return state.delay
            }
        }

        try await effectiveDelay.apply()

        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        let resolution = state.withLock { state -> Resolution in
            if !state.queuedResponses.isEmpty {
                return .response(state.queuedResponses.removeFirst())
            }
            if let handler = state.handler {
                return .handler(handler)
            }
            return .response(state.defaultResponse)
        }

        switch resolution {
        case .response(let response):
            switch response {
            case .success(let value):
                return value
            case .failure(let error):
                throw error
            }
        case .handler(let handler):
            do {
                return try await handler(input)
            } catch is CancellationError {
                throw ObserveError.cancelled
            }
        }
    }
}
