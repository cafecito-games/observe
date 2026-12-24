// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Thread-safe task holder allowing ``DashboardStore/deinit`` to cancel polling, unary refreshes,
/// widget retries, and active SSE log stream tasks without touching `@MainActor`-isolated state
/// under Swift 6 strict concurrency.
internal final class DashboardStoreTaskBag: @unchecked Sendable {
    private let lock = NSLock()
    private var pollingTask: Task<Void, Never>?
    private var refreshTask: Task<Void, Never>?
    private var widgetRetryTasks: [DashboardRequestKey: Task<Void, Never>] = [:]
    private var streamTasks: [CanonicalLogStreamRequest: Task<Void, Never>] = [:]

    internal var activeRefreshTask: Task<Void, Never>? {
        lock.withLock { refreshTask }
    }

    internal var activeStreamRequests: Set<CanonicalLogStreamRequest> {
        lock.withLock { Set(streamTasks.keys) }
    }

    internal func replacePollingAndRefresh(
        pollingTask newPolling: Task<Void, Never>?,
        refreshTask newRefresh: Task<Void, Never>?
    ) {
        let tasksToCancel: [Task<Void, Never>] = lock.withLock {
            var old: [Task<Void, Never>] = []
            if let existingPolling = pollingTask {
                old.append(existingPolling)
            }
            if let existingRefresh = refreshTask {
                old.append(existingRefresh)
            }
            old.append(contentsOf: widgetRetryTasks.values)
            widgetRetryTasks.removeAll()
            pollingTask = newPolling
            refreshTask = newRefresh
            return old
        }
        for task in tasksToCancel {
            task.cancel()
        }
    }

    internal func replacePollingOnly(_ newPolling: Task<Void, Never>?) {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = pollingTask
            pollingTask = newPolling
            return old
        }
        previous?.cancel()
    }

    internal func replaceRefreshTask(_ newRefresh: Task<Void, Never>?) {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = refreshTask
            refreshTask = newRefresh
            return old
        }
        previous?.cancel()
    }

    internal func clearRefreshTaskIfMatching(_ target: Task<Void, Never>) {
        lock.withLock {
            if refreshTask == target {
                refreshTask = nil
            }
        }
    }

    internal func setWidgetRetryTask(
        _ task: Task<Void, Never>?,
        for key: DashboardRequestKey
    ) {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = widgetRetryTasks[key]
            widgetRetryTasks[key] = task
            return old
        }
        previous?.cancel()
    }

    internal func clearWidgetRetryTaskIfMatching(
        _ target: Task<Void, Never>,
        for key: DashboardRequestKey
    ) {
        lock.withLock {
            if widgetRetryTasks[key] == target {
                widgetRetryTasks.removeValue(forKey: key)
            }
        }
    }

    internal func setStreamTask(
        _ task: Task<Void, Never>?,
        for request: CanonicalLogStreamRequest
    ) {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = streamTasks[request]
            streamTasks[request] = task
            return old
        }
        previous?.cancel()
    }

    internal func cancelStream(for request: CanonicalLogStreamRequest) {
        setStreamTask(nil, for: request)
    }

    internal func cancelPollingAndRefresh() {
        replacePollingAndRefresh(pollingTask: nil, refreshTask: nil)
    }

    internal func cancelAllStreams() {
        let tasksToCancel: [Task<Void, Never>] = lock.withLock {
            let old = Array(streamTasks.values)
            streamTasks.removeAll()
            return old
        }
        for task in tasksToCancel {
            task.cancel()
        }
    }

    internal func cancelAll() {
        let tasksToCancel: [Task<Void, Never>] = lock.withLock {
            var old: [Task<Void, Never>] = []
            if let existingPolling = pollingTask {
                old.append(existingPolling)
            }
            if let existingRefresh = refreshTask {
                old.append(existingRefresh)
            }
            old.append(contentsOf: widgetRetryTasks.values)
            old.append(contentsOf: streamTasks.values)
            pollingTask = nil
            refreshTask = nil
            widgetRetryTasks.removeAll()
            streamTasks.removeAll()
            return old
        }
        for task in tasksToCancel {
            task.cancel()
        }
    }

    deinit {
        cancelAll()
    }
}
