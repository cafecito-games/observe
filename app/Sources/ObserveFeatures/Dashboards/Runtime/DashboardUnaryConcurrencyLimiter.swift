// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Cancellation-safe FIFO concurrency limiter enforcing the board-wide maximum number of
/// simultaneous unary requests across metric discovery, plan queries, widget retries, and
/// issue-sparkline detail fetches.
internal actor DashboardUnaryConcurrencyLimiter {
    private let maxPermits: Int
    private var activePermits = 0
    private var waiters: [(id: UUID, continuation: CheckedContinuation<Void, any Error>)] = []

    internal init(maxPermits: Int) {
        self.maxPermits = max(1, maxPermits)
    }

    internal func withPermit<T: Sendable>(
        _ operation: @Sendable () async throws -> T
    ) async throws -> T {
        try await acquire()
        defer { release() }
        return try await operation()
    }

    private func acquire() async throws {
        try Task.checkCancellation()
        if activePermits < maxPermits {
            activePermits += 1
            return
        }

        let waiterID = UUID()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, any Error>) in
                if Task.isCancelled {
                    continuation.resume(throwing: CancellationError())
                    return
                }
                if activePermits < maxPermits {
                    activePermits += 1
                    continuation.resume()
                    return
                }
                waiters.append((id: waiterID, continuation: continuation))
            }
        } onCancel: {
            Task {
                await self.cancelWaiter(id: waiterID)
            }
        }
    }

    private func cancelWaiter(id: UUID) {
        guard let index = waiters.firstIndex(where: { $0.id == id }) else {
            return
        }
        let waiter = waiters.remove(at: index)
        waiter.continuation.resume(throwing: CancellationError())
    }

    private func release() {
        if !waiters.isEmpty {
            let next = waiters.removeFirst()
            next.continuation.resume()
            return
        }
        activePermits = max(0, activePermits - 1)
    }
}
