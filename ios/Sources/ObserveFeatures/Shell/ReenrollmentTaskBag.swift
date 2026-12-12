// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Thread-safe bag holding the re-enrollment handlers ``ObserveAppShellStore`` dispatches
/// asynchronously when the push coordinator reports an authentication failure, so the handlers can
/// be awaited by callers that need their outcome and cancelled when the shell store is torn down.
internal final class ReenrollmentTaskBag: @unchecked Sendable {
    private let lock = NSLock()
    private var tasks: [UUID: Task<Void, Never>] = [:]

    func insert(_ task: Task<Void, Never>, id: UUID) {
        lock.withLock { tasks[id] = task }
    }

    func remove(id: UUID) {
        lock.withLock { tasks.removeValue(forKey: id) }
    }

    /// Removes and returns every tracked handler, leaving the bag empty.
    func drain() -> [Task<Void, Never>] {
        lock.withLock {
            let active = Array(tasks.values)
            tasks.removeAll()
            return active
        }
    }

    deinit {
        for task in drain() {
            task.cancel()
        }
    }
}
