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
