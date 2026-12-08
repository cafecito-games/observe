// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import os

/// Time source used by cached services to evaluate TTL expiration and relative query windows.
public typealias ObserveClock = @Sendable () -> Date

/// Thread-safe, per-key TTL cache with in-flight request coalescing and safe partial cancellation.
///
/// Concurrent callers requesting the same key while a fetch is already in flight share one
/// underlying network operation. Cancelling a single caller immediately cancels only that caller
/// with ``ObserveError/cancelled`` without disturbing other live callers; cancelling every waiter
/// cancels the shared underlying task.
public final class CoalescingTTLCache<Key: Hashable & Sendable, Value: Sendable>: Sendable {
    private struct CacheEntry: Sendable {
        let value: Value
        let expiresAt: Date
    }

    private struct InFlightEntry: Sendable {
        let key: Key
        var waiterIDs: Set<UUID>
        var task: Task<Void, Never>?
        var isInvalidated: Bool
    }

    private enum WaiterState: Sendable {
        case pending
        case earlyCancelled
        case waiting(entryID: UInt64, continuation: CheckedContinuation<Value, any Error>)
    }

    private enum AttachAction: Sendable {
        case resumeImmediate(Result<Value, any Error>)
        case waitForExisting
        case startFetch(entryID: UInt64)
    }

    private struct State: Sendable {
        var ttl: TimeInterval
        var entries: [Key: CacheEntry] = [:]
        var inFlight: [UInt64: InFlightEntry] = [:]
        var activeEntryIDByKey: [Key: UInt64] = [:]
        var waiters: [UUID: WaiterState] = [:]
        var nextEntryID: UInt64 = 1
    }

    private let clock: ObserveClock
    private let state: OSAllocatedUnfairLock<State>

    /// Default time-to-live (in seconds) applied to cached entries. Setting `0` disables caching
    /// while preserving in-flight request coalescing.
    public var ttl: TimeInterval {
        get { state.withLock { $0.ttl } }
        set {
            let normalized = Self.normalizeTTL(newValue)
            state.withLock { $0.ttl = normalized }
        }
    }

    /// Number of currently stored unexpired entries in the cache.
    public var cachedCount: Int {
        let now = clock()
        return state.withLock { state in
            pruneExpiredEntries(in: &state, now: now)
            return state.entries.count
        }
    }

    /// Raw entry dictionary count exposed internally for verifying expired-entry eviction in tests.
    internal var rawStoredEntryCount: Int {
        state.withLock { $0.entries.count }
    }

    /// Creates a cache with a configurable TTL and injectable clock.
    public init(
        ttl: TimeInterval,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.clock = now
        self.state = OSAllocatedUnfairLock(initialState: State(ttl: Self.normalizeTTL(ttl)))
    }

    /// Returns a cached value if unexpired, joins an identical in-flight fetch if one is active,
    /// or runs `fetch` and shares its result with any concurrent callers for `key`.
    public func value(
        for key: Key,
        ttl overrideTTL: TimeInterval? = nil,
        fetch: @escaping @Sendable () async throws -> Value
    ) async throws -> Value {
        if Task.isCancelled {
            throw ObserveError.cancelled
        }

        let now = clock()
        if let cached = fastCacheLookup(for: key, overrideTTL: overrideTTL, now: now) {
            return cached
        }

        let waiterID = UUID()
        state.withLock { $0.waiters[waiterID] = .pending }

        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                self.handleWaiterAttachment(
                    waiterID: waiterID,
                    key: key,
                    overrideTTL: overrideTTL,
                    continuation: continuation,
                    fetch: fetch
                )
            }
        } onCancel: {
            self.cancelWaiter(waiterID: waiterID)
        }
    }

    /// Evicts the cached entry for `key` and marks any in-flight fetch for `key` as stale so it
    /// will not repopulate the cache upon completion.
    public func invalidate(for key: Key) {
        state.withLock { state in
            state.entries.removeValue(forKey: key)
            markActiveInFlightInvalidated(for: key, in: &state)
        }
    }

    /// Evicts cached entries matching `predicate` and marks matching in-flight fetches as stale.
    public func invalidate(where predicate: @Sendable (Key) -> Bool) {
        state.withLock { state in
            for key in Array(state.entries.keys) where predicate(key) {
                state.entries.removeValue(forKey: key)
            }
            for key in Array(state.activeEntryIDByKey.keys) where predicate(key) {
                markActiveInFlightInvalidated(for: key, in: &state)
            }
        }
    }

    /// Evicts all cached entries and marks all active in-flight fetches as stale so subsequent
    /// reads start fresh requests.
    public func invalidateAll() {
        state.withLock { state in
            state.entries.removeAll()
            let activeEntryIDs = Array(state.activeEntryIDByKey.values)
            state.activeEntryIDByKey.removeAll()
            for entryID in activeEntryIDs {
                if var entry = state.inFlight[entryID] {
                    entry.isInvalidated = true
                    state.inFlight[entryID] = entry
                }
            }
        }
    }
}

extension CoalescingTTLCache {
    private func markActiveInFlightInvalidated(for key: Key, in state: inout State) {
        guard let activeEntryID = state.activeEntryIDByKey.removeValue(forKey: key) else {
            return
        }
        guard var entry = state.inFlight[activeEntryID] else {
            return
        }
        entry.isInvalidated = true
        state.inFlight[activeEntryID] = entry
    }

    private func handleWaiterAttachment(
        waiterID: UUID,
        key: Key,
        overrideTTL: TimeInterval?,
        continuation: CheckedContinuation<Value, any Error>,
        fetch: @escaping @Sendable () async throws -> Value
    ) {
        let action = attachWaiter(
            waiterID: waiterID,
            key: key,
            overrideTTL: overrideTTL,
            continuation: continuation
        )
        switch action {
        case .resumeImmediate(let result):
            continuation.resume(with: result)
        case .waitForExisting:
            break
        case .startFetch(let entryID):
            let task = Task {
                let result: Result<Value, any Error>
                do {
                    let fetched = try await fetch()
                    result = .success(fetched)
                } catch {
                    result = .failure(ObserveError.classify(error))
                }
                self.completeInFlight(entryID: entryID, overrideTTL: overrideTTL, result: result)
            }
            attachTask(task, entryID: entryID)
        }
    }

    private func pruneExpiredEntries(in state: inout State, now: Date) {
        for (entryKey, entry) in state.entries where now >= entry.expiresAt {
            state.entries.removeValue(forKey: entryKey)
        }
    }

    private func fastCacheLookup(
        for key: Key,
        overrideTTL: TimeInterval?,
        now: Date
    ) -> Value? {
        state.withLock { state in
            pruneExpiredEntries(in: &state, now: now)
            let effectiveTTL = Self.normalizeTTL(overrideTTL ?? state.ttl)
            guard effectiveTTL > 0, let cached = state.entries[key] else {
                return nil
            }
            return cached.value
        }
    }

    private func attachWaiter(
        waiterID: UUID,
        key: Key,
        overrideTTL: TimeInterval?,
        continuation: CheckedContinuation<Value, any Error>
    ) -> AttachAction {
        let now = clock()
        return state.withLock { state in
            pruneExpiredEntries(in: &state, now: now)

            if case .earlyCancelled = state.waiters[waiterID] {
                state.waiters.removeValue(forKey: waiterID)
                return .resumeImmediate(.failure(ObserveError.cancelled))
            }

            let effectiveTTL = Self.normalizeTTL(overrideTTL ?? state.ttl)
            if effectiveTTL > 0, let cached = state.entries[key] {
                state.waiters.removeValue(forKey: waiterID)
                return .resumeImmediate(.success(cached.value))
            }

            if let existingID = state.activeEntryIDByKey[key], var existing = state.inFlight[existingID] {
                existing.waiterIDs.insert(waiterID)
                state.inFlight[existingID] = existing
                state.waiters[waiterID] = .waiting(entryID: existingID, continuation: continuation)
                return .waitForExisting
            }

            let entryID = state.nextEntryID
            state.nextEntryID &+= 1
            state.inFlight[entryID] = InFlightEntry(
                key: key,
                waiterIDs: [waiterID],
                task: nil,
                isInvalidated: false
            )
            state.activeEntryIDByKey[key] = entryID
            state.waiters[waiterID] = .waiting(entryID: entryID, continuation: continuation)
            return .startFetch(entryID: entryID)
        }
    }

    private func attachTask(_ task: Task<Void, Never>, entryID: UInt64) {
        let shouldCancel = state.withLock { state -> Bool in
            guard var entry = state.inFlight[entryID] else {
                return true
            }
            entry.task = task
            state.inFlight[entryID] = entry
            return false
        }
        if shouldCancel {
            task.cancel()
        }
    }

    private func cancelWaiter(waiterID: UUID) {
        let cancelOutcome = state.withLock { state -> (CheckedContinuation<Value, any Error>?, Task<Void, Never>?) in
            guard let waiterState = state.waiters[waiterID] else {
                return (nil, nil)
            }
            switch waiterState {
            case .pending:
                state.waiters[waiterID] = .earlyCancelled
                return (nil, nil)
            case .earlyCancelled:
                return (nil, nil)
            case .waiting(let entryID, let continuation):
                state.waiters.removeValue(forKey: waiterID)
                guard var entry = state.inFlight[entryID] else {
                    return (continuation, nil)
                }
                entry.waiterIDs.remove(waiterID)
                if entry.waiterIDs.isEmpty {
                    state.inFlight.removeValue(forKey: entryID)
                    if state.activeEntryIDByKey[entry.key] == entryID {
                        state.activeEntryIDByKey.removeValue(forKey: entry.key)
                    }
                    return (continuation, entry.task)
                }
                state.inFlight[entryID] = entry
                return (continuation, nil)
            }
        }

        cancelOutcome.0?.resume(throwing: ObserveError.cancelled)
        cancelOutcome.1?.cancel()
    }

    private func completeInFlight(
        entryID: UInt64,
        overrideTTL: TimeInterval?,
        result: Result<Value, any Error>
    ) {
        let now = clock()
        let continuations = state.withLock { state -> [CheckedContinuation<Value, any Error>] in
            pruneExpiredEntries(in: &state, now: now)
            guard let entry = state.inFlight.removeValue(forKey: entryID) else {
                return []
            }
            if state.activeEntryIDByKey[entry.key] == entryID {
                state.activeEntryIDByKey.removeValue(forKey: entry.key)
            }

            let effectiveTTL = Self.normalizeTTL(overrideTTL ?? state.ttl)
            if case .success(let value) = result, !entry.isInvalidated, effectiveTTL > 0 {
                state.entries[entry.key] = CacheEntry(
                    value: value,
                    expiresAt: now.addingTimeInterval(effectiveTTL)
                )
            }

            var resolved: [CheckedContinuation<Value, any Error>] = []
            resolved.reserveCapacity(entry.waiterIDs.count)
            for waiterID in entry.waiterIDs {
                if case .waiting(_, let continuation) = state.waiters.removeValue(forKey: waiterID) {
                    resolved.append(continuation)
                }
            }
            return resolved
        }

        for continuation in continuations {
            continuation.resume(with: result)
        }
    }

    private static func normalizeTTL(_ rawValue: TimeInterval) -> TimeInterval {
        guard rawValue.isFinite, rawValue > 0 else {
            return 0
        }
        return rawValue
    }
}
