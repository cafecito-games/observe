// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

internal final class DashboardTestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_200_000)) {
        self.current = initial
    }

    var now: Date {
        lock.withLock { current }
    }

    func advance(by seconds: TimeInterval) {
        lock.withLock {
            current = current.addingTimeInterval(seconds)
        }
    }
}

internal final class DashboardSleepController: Sendable {
    private let lock = NSLock()
    private nonisolated(unsafe) var recordedDurations: [Duration] = []
    private let gate = FakeSuspensionGate()

    var durations: [Duration] {
        lock.withLock { recordedDurations }
    }

    func sleep(_ duration: Duration) async throws {
        lock.withLock {
            recordedDurations.append(duration)
        }
        try await gate.wait()
    }

    func waitUntilSleeps(atLeast count: Int) async {
        await gate.waitUntilArrivals(atLeast: count)
    }

    func releaseNext() {
        gate.releaseNext()
    }

    func releaseAll() {
        gate.releaseAll()
    }
}

internal final class DashboardConcurrencyTracker: @unchecked Sendable {
    private let lock = NSLock()
    private var currentInFlight = 0
    private var peakInFlight = 0
    private var totalStarted = 0

    var current: Int {
        lock.withLock { currentInFlight }
    }

    var peak: Int {
        lock.withLock { peakInFlight }
    }

    var started: Int {
        lock.withLock { totalStarted }
    }

    func begin() {
        lock.withLock {
            currentInFlight += 1
            totalStarted += 1
            if currentInFlight > peakInFlight {
                peakInFlight = currentInFlight
            }
        }
    }

    func end() {
        lock.withLock {
            currentInFlight = max(0, currentInFlight - 1)
        }
    }
}

internal final class LockedTestBox<Value: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: Value

    init(_ initial: Value) {
        self.storage = initial
    }

    var value: Value {
        get { lock.withLock { storage } }
        set { lock.withLock { storage = newValue } }
    }

    func withLock<R>(_ body: (inout Value) -> R) -> R {
        lock.withLock { body(&storage) }
    }
}

internal enum DashboardRuntimeTestFixtures {
    static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    static func makeMetricResult(
        name: String,
        value: Double = 42,
        at timestamp: Date = baseNow
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: name,
            from: timestamp.addingTimeInterval(-3_600),
            to: timestamp,
            step: 60,
            series: [
                MetricSeries(
                    name: name,
                    type: .gauge,
                    points: [
                        MetricPoint(
                            timestamp: timestamp,
                            values: ["avg": value],
                            count: 1
                        )
                    ]
                )
            ]
        )
    }

    static func makeIssueGroup(
        id: String,
        title: String? = nil,
        eventCount: Int64 = 10,
        lastSeenOffset: TimeInterval = -60,
        firstSeenOffset: TimeInterval = -3_600
    ) -> IssueGroup {
        IssueGroup(
            groupID: id,
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: title ?? "Issue \(id)",
            culprit: "service.handler",
            service: "api",
            firstSeen: baseNow.addingTimeInterval(firstSeenOffset),
            lastSeen: baseNow.addingTimeInterval(lastSeenOffset),
            eventCount: eventCount,
            lastEventID: "evt-\(id)",
            lastRelease: "v1.0.0",
            lastEnvironment: "prod"
        )
    }

    static func makeIssueDetail(groupID: String, eventCount: Int = 3) -> IssueDetail {
        let issue = makeIssueGroup(id: groupID, eventCount: Int64(eventCount))
        let events = (0..<eventCount).map { index in
            EventRecord(
                eventID: "evt-\(groupID)-\(index)",
                groupID: groupID,
                timestamp: baseNow.addingTimeInterval(-Double(index + 1) * 3_600),
                projectID: "1",
                level: .error,
                service: "api",
                title: issue.title
            )
        }
        return IssueDetail(issue: issue, events: events)
    }

    static func makeLogRecord(
        id: Int64?,
        offsetSeconds: TimeInterval,
        body: String,
        level: LogLevel = .error
    ) -> LogRecord {
        LogRecord(
            recordID: id,
            timestamp: baseNow.addingTimeInterval(offsetSeconds),
            projectID: "1",
            level: level,
            service: "api",
            environment: "prod",
            body: body
        )
    }

    static func makeAlertSnapshot(now: Date = baseNow) -> AlertsSnapshot {
        AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: "payments/high-latency",
                    status: .firing,
                    severity: .critical,
                    since: now.addingTimeInterval(-300),
                    lastEvaluatedAt: now,
                    lastValue: 950,
                    lastMessage: "Latency high"
                ),
                AlertState(
                    ruleID: "payments/error-rate",
                    status: .pending,
                    severity: .warning,
                    since: now.addingTimeInterval(-60),
                    lastEvaluatedAt: now,
                    lastValue: 5.5,
                    lastMessage: "Error rate rising"
                ),
                AlertState(
                    ruleID: "auth/login-errors",
                    status: .ok,
                    severity: .info,
                    since: now.addingTimeInterval(-1_800),
                    lastEvaluatedAt: now,
                    lastValue: 0,
                    lastMessage: "Healthy"
                ),
            ],
            history: []
        )
    }

    @MainActor
    static func makePublishedCatalog(
        records: [DashboardRecord],
        services: FakeObserveServices,
        now: Date = baseNow
    ) async -> DashboardCatalogStore {
        let summaries = records.map { record in
            DashboardSummary(
                name: record.name,
                title: record.document.title,
                project: record.document.project,
                revision: record.revision,
                updatedAt: record.updatedAt,
                updatedBy: record.updatedBy,
                widgetCount: record.document.widgetCount
            )
        }
        services.dashboards.setListResponse(.success(summaries))
        services.dashboards.setRecordHandler { request in
            if let match = records.first(where: { $0.name == request.name }) {
                return match
            }
            throw ObserveError.notFound(message: "Dashboard '\(request.name)' not found.")
        }
        let catalog = DashboardCatalogStore(
            serverProfileID: "profile-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository(),
            now: { now }
        )
        await catalog.load()
        return catalog
    }

    static func makePublishedRecord(
        document: DashboardDocument,
        revision: Int64 = 1,
        updatedAt: Date = baseNow
    ) -> DashboardRecord {
        DashboardRecord(
            name: document.dashboard,
            revision: revision,
            createdAt: baseNow,
            updatedAt: updatedAt,
            updatedBy: "ops@example.com",
            document: document
        )
    }

    @MainActor
    static func waitUntil(
        timeoutIterations: Int = 300,
        _ condition: @MainActor () -> Bool
    ) async {
        for _ in 0..<timeoutIterations {
            if condition() {
                return
            }
            await Task.yield()
            try? await Task.sleep(for: .milliseconds(5))
        }
    }
}
