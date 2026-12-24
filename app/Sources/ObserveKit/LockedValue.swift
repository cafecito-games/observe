// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import os

/// Minimal `Sendable` wrapper around `OSAllocatedUnfairLock` for lock-protected state.
internal final class LockedValue<Value: Sendable>: Sendable {
    private let lock: OSAllocatedUnfairLock<Value>

    internal init(_ initialValue: Value) {
        self.lock = OSAllocatedUnfairLock(initialState: initialValue)
    }

    internal func withLock<Result: Sendable>(
        _ body: @Sendable (inout Value) throws -> Result
    ) rethrows -> Result {
        try lock.withLock(body)
    }
}
