// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

internal enum IssueTestFixtures {
    static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    static func makeIssue(
        groupID: String,
        status: IssueStatus = .unresolved,
        level: EventLevel = .error,
        title: String? = nil,
        culprit: String? = "pg.query",
        service: String? = "checkout-api",
        firstSeenOffset: TimeInterval = -3_600,
        lastSeenOffset: TimeInterval = -300,
        eventCount: Int64 = 42,
        release: String? = "v2.18.0"
    ) -> IssueGroup {
        IssueGroup(
            groupID: groupID,
            projectID: "1",
            status: status,
            level: level,
            title: title ?? "Issue \(groupID)",
            culprit: culprit,
            service: service,
            firstSeen: referenceDate.addingTimeInterval(firstSeenOffset),
            lastSeen: referenceDate.addingTimeInterval(lastSeenOffset),
            eventCount: eventCount,
            lastEventID: "evt-\(groupID)",
            lastRelease: release,
            lastEnvironment: "production"
        )
    }

    static func makeEvent(
        id: String,
        groupID: String,
        offset: TimeInterval
    ) -> EventRecord {
        EventRecord(
            eventID: id,
            groupID: groupID,
            timestamp: referenceDate.addingTimeInterval(offset),
            projectID: "1",
            level: .error,
            service: "checkout-api",
            title: "TimeoutError"
        )
    }

    @MainActor
    static func makeStore(
        service: FakeIssueService,
        initialQuery: IssueListQuery = IssueListQuery(),
        debounceDuration: Duration = .zero,
        debounceSleeper: @escaping @Sendable (Duration) async throws -> Void = { _ in },
        now: Date = referenceDate,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) -> IssueStore {
        IssueStore(
            issueService: service,
            initialQuery: initialQuery,
            serverURL: URL(string: "https://observe.example.com"),
            searchDebounceDuration: debounceDuration,
            debounceSleeper: debounceSleeper,
            now: { now },
            onReenrollmentRequired: onReenrollmentRequired
        )
    }
}

internal final class IssueTestFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var flag = false

    var value: Bool {
        lock.withLock { flag }
    }

    func setTrue() {
        lock.withLock { flag = true }
    }
}

internal final class IssueTestSignal: @unchecked Sendable {
    private let lock = NSLock()
    private var isSignaled = false
    private var continuations: [CheckedContinuation<Void, Never>] = []

    func signal() {
        let toResume: [CheckedContinuation<Void, Never>] = lock.withLock {
            isSignaled = true
            let pending = continuations
            continuations.removeAll()
            return pending
        }
        for continuation in toResume {
            continuation.resume()
        }
    }

    func wait() async {
        await withCheckedContinuation { continuation in
            let resumeNow: Bool = lock.withLock {
                if isSignaled {
                    return true
                }
                continuations.append(continuation)
                return false
            }
            if resumeNow {
                continuation.resume()
            }
        }
    }
}

internal final class IssueDebounceGate: @unchecked Sendable {
    private let lock = NSLock()
    private var waiters: [UUID: CheckedContinuation<Void, any Error>] = [:]
    private var cancelledIDs: Set<UUID> = []
    private var arrivalWaiters: [CheckedContinuation<Void, Never>] = []

    func wait() async throws {
        try Task.checkCancellation()
        let waiterID = UUID()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                let result: (cancelled: Bool, arrivals: [CheckedContinuation<Void, Never>]) = lock.withLock {
                    if Task.isCancelled || cancelledIDs.remove(waiterID) != nil {
                        return (true, [])
                    }
                    waiters[waiterID] = continuation
                    let pending = arrivalWaiters
                    arrivalWaiters.removeAll()
                    return (false, pending)
                }
                if result.cancelled {
                    continuation.resume(throwing: CancellationError())
                } else {
                    for arrival in result.arrivals {
                        arrival.resume()
                    }
                }
            }
        } onCancel: {
            let continuation: CheckedContinuation<Void, any Error>? = lock.withLock {
                if let existing = waiters.removeValue(forKey: waiterID) {
                    return existing
                }
                cancelledIDs.insert(waiterID)
                return nil
            }
            continuation?.resume(throwing: CancellationError())
        }
    }

    func waitUntilWaiterRegistered() async {
        await withCheckedContinuation { continuation in
            let alreadyWaiting: Bool = lock.withLock {
                if !waiters.isEmpty {
                    return true
                }
                arrivalWaiters.append(continuation)
                return false
            }
            if alreadyWaiting {
                continuation.resume()
            }
        }
    }

    func releaseAll() {
        let pending: [CheckedContinuation<Void, any Error>] = lock.withLock {
            let all = Array(waiters.values)
            waiters.removeAll()
            return all
        }
        for continuation in pending {
            continuation.resume()
        }
    }
}
