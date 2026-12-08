// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Standard asynchronous loading phase exposed by every Observe feature store.
public enum Loadable<Value: Sendable>: Sendable {
    case idle
    case loading
    case loaded(Value)
    case failed(ObserveError)

    /// Loaded payload when in `.loaded`, otherwise `nil`.
    public var value: Value? {
        if case .loaded(let value) = self {
            return value
        }
        return nil
    }

    /// Error when in `.failed`, otherwise `nil`.
    public var error: ObserveError? {
        if case .failed(let error) = self {
            return error
        }
        return nil
    }

    /// Whether no load has started yet.
    public var isIdle: Bool {
        if case .idle = self {
            return true
        }
        return false
    }

    /// Whether a load is currently in flight.
    public var isLoading: Bool {
        if case .loading = self {
            return true
        }
        return false
    }

    /// Whether a value has been loaded successfully.
    public var isLoaded: Bool {
        if case .loaded = self {
            return true
        }
        return false
    }

    /// Whether the most recent load failed.
    public var isFailed: Bool {
        if case .failed = self {
            return true
        }
        return false
    }

    /// Transforms the `.loaded` value while preserving `.idle`, `.loading`, and `.failed` states.
    public func map<Transformed: Sendable>(
        _ transform: (Value) -> Transformed
    ) -> Loadable<Transformed> {
        switch self {
        case .idle:
            return .idle
        case .loading:
            return .loading
        case .loaded(let value):
            return .loaded(transform(value))
        case .failed(let error):
            return .failed(error)
        }
    }

    /// Chains a transformation returning another `Loadable` over a `.loaded` value.
    public func flatMap<Transformed: Sendable>(
        _ transform: (Value) -> Loadable<Transformed>
    ) -> Loadable<Transformed> {
        switch self {
        case .idle:
            return .idle
        case .loading:
            return .loading
        case .loaded(let value):
            return transform(value)
        case .failed(let error):
            return .failed(error)
        }
    }
}

extension Loadable: Equatable where Value: Equatable {}

extension Loadable: Hashable where Value: Hashable {}
