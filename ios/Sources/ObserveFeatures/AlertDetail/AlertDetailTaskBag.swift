// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Thread-safe task bag allowing ``AlertDetailStore/deinit`` to cancel active background tasks
/// without touching `@MainActor`-isolated state under Swift 6 strict concurrency.
internal final class AlertDetailTaskBag: @unchecked Sendable {
    private struct Entry {
        let id: UUID
        let task: Task<Void, Never>
    }

    private let lock = NSLock()
    private var entries: [String: Entry] = [:]

    func hasActiveTask(forKey key: String) -> Bool {
        lock.withLock { entries[key] != nil }
    }

    @discardableResult
    func replaceTask(_ task: Task<Void, Never>?, forKey key: String, id: UUID = UUID()) -> UUID {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = entries[key]?.task
            if let task {
                entries[key] = Entry(id: id, task: task)
            } else {
                entries.removeValue(forKey: key)
            }
            return old
        }
        previous?.cancel()
        return id
    }

    func clearTask(forKey key: String, id: UUID) {
        lock.withLock {
            if entries[key]?.id == id {
                entries.removeValue(forKey: key)
            }
        }
    }

    func cancelAll() {
        let active: [Task<Void, Never>] = lock.withLock {
            let all = entries.values.map(\.task)
            entries.removeAll()
            return all
        }
        for task in active {
            task.cancel()
        }
    }

    deinit {
        cancelAll()
    }
}
