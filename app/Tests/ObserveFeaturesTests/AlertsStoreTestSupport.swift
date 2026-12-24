// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

/// Deterministic mutable clock for store tests without importing `os`.
internal final class AlertsTestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ initial: Date) {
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

internal enum AlertsStoreTestFixtures {
    static let gmtTimeZone = TimeZone(secondsFromGMT: 0)!
    static let gregorianCalendar: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = gmtTimeZone
        return calendar
    }()

    /// `2026-12-08T15:31:16Z`, 6 minutes after `slow-tick-p99` started firing in the contract fixture.
    static let fixtureNow = Date(timeIntervalSince1970: 1_796_743_876)

    static func makeMixedFiringPendingAndHealthySnapshot(now: Date = fixtureNow) -> AlertsSnapshot {
        var states: [AlertState] = [
            AlertState(
                ruleID: "api-latency-p99",
                groupKey: "service=checkout-api,env=prod",
                status: .firing,
                severity: .critical,
                since: now.addingTimeInterval(-360),
                lastEvaluatedAt: now,
                lastValue: 1_284,
                lastMessage:
                    "Metric api.latency_ms (p99) [service=checkout-api,env=prod] = 1284 breached threshold (> 800)"
            ),
            AlertState(
                ruleID: "error-log-spike",
                status: .firing,
                severity: .warning,
                since: now.addingTimeInterval(-120),
                lastEvaluatedAt: now,
                lastValue: 87,
                lastMessage: "Matched 87 logs in 1m (threshold > 50)"
            ),
            AlertState(
                ruleID: "crash-free-rate",
                groupKey: "service=ios-app",
                status: .pending,
                severity: .warning,
                since: now.addingTimeInterval(-60),
                lastEvaluatedAt: now,
                lastValue: 99.42,
                lastMessage:
                    "Metric sessions.crash_free_pct (avg) [service=ios-app] = 99.42 breached threshold (< 99.5)"
            ),
        ]
        for index in 1...14 {
            states.append(
                AlertState(
                    ruleID: "healthy-rule-\(index)",
                    status: .ok,
                    severity: .warning,
                    since: now.addingTimeInterval(-7_200),
                    lastEvaluatedAt: now,
                    lastValue: Double(index),
                    lastMessage: "Metric healthy.metric.\(index) (avg) = \(index) within threshold (> 100)"
                )
            )
        }
        return AlertsSnapshot(states: states, history: [])
    }

    static func makeOrderingSnapshot(now: Date = fixtureNow) -> AlertsSnapshot {
        AlertsSnapshot(
            states: makeOrderingStates(now: now),
            history: makeOrderingHistory(now: now)
        )
    }

    private static func makeOrderingStates(now: Date) -> [AlertState] {
        [
            makeState("pending-warning-older", status: .pending, severity: .warning, ago: 600, now: now),
            makeState("pending-critical", status: .pending, severity: .critical, ago: 900, now: now),
            makeState("pending-warning-newer", status: .pending, severity: .warning, ago: 120, now: now),
            makeState("resolved-critical-rule", status: .ok, severity: .critical, ago: 1_800, now: now),
            makeState("resolved-warning-newer", status: .ok, severity: .warning, ago: 600, now: now),
            makeState("resolved-warning-older", status: .ok, severity: .warning, ago: 3_600, now: now),
            makeState("resolved-info-rule", status: .ok, severity: .info, ago: 60, now: now),
        ]
    }

    private static func makeOrderingHistory(now: Date) -> [AlertTransition] {
        [
            makeTransition(
                1, "resolved-yesterday", ago: 26 * 3_600,
                summary: "Metric host.cpu (avg) = 1.2 within threshold (> 4.0)", now: now),
            makeTransition(2, "pending-cleared", from: .pending, ago: 300, summary: "Cleared before firing", now: now),
            makeTransition(
                3, "resolved-info-rule", ago: 60, summary: "Metric info.metric (avg) = 2 within threshold (> 5)",
                now: now),
            makeTransition(
                4, "resolved-warning-older", ago: 3_600,
                summary: "Metric host.cpu.load (avg) = 2.1 within threshold (> 4.0)", now: now),
            makeTransition(
                5, "resolved-warning-newer", ago: 7_200, summary: "Metric cache.miss (avg) = 1 within threshold (> 10)",
                now: now),
            makeTransition(
                6, "resolved-warning-newer", ago: 840, summary: "Metric cache.miss (avg) = 1 within threshold (> 10)",
                now: now),
            makeTransition(
                7, "resolved-critical-rule", ago: 1_800,
                summary: "Metric db.connections (max) = 40 within threshold (> 90)", now: now),
        ]
    }

    private static func makeState(
        _ ruleID: String,
        status: AlertStatus,
        severity: AlertSeverity,
        ago seconds: TimeInterval,
        now: Date
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            status: status,
            severity: severity,
            since: now.addingTimeInterval(-seconds),
            lastEvaluatedAt: now
        )
    }

    private static func makeTransition(
        _ id: Int64,
        _ ruleID: String,
        from fromStatus: AlertStatus = .firing,
        ago seconds: TimeInterval,
        summary: String,
        now: Date
    ) -> AlertTransition {
        AlertTransition(
            id: id,
            ruleID: ruleID,
            transitionedAt: now.addingTimeInterval(-seconds),
            fromStatus: fromStatus,
            toStatus: .ok,
            summary: summary,
            notified: fromStatus == .firing
        )
    }

    static func makeSampleMetricService(now: Date = fixtureNow) -> FakeMetricService {
        FakeMetricService(
            metricQueryResponse: .success(
                MetricQueryResult(
                    name: "series",
                    from: now.addingTimeInterval(-3_600),
                    to: now,
                    step: 60,
                    series: [
                        MetricSeries(
                            name: "series",
                            type: .gauge,
                            points: [
                                MetricPoint(
                                    timestamp: now.addingTimeInterval(-300),
                                    values: ["avg": 10, "p99": 900],
                                    count: 1
                                ),
                                MetricPoint(
                                    timestamp: now,
                                    values: ["avg": 20, "p99": 1_284],
                                    count: 1
                                ),
                            ]
                        )
                    ]
                )
            )
        )
    }

    @MainActor
    static func makeStore(
        alertService: any AlertService,
        metricService: any MetricService,
        now: @escaping ObserveClock = { fixtureNow },
        sleep: @escaping NowPollingSleep = { _ in try await Task.sleep(for: .seconds(60)) },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onSelectRule: (@MainActor (String, TimeRange) -> Void)? = nil
    ) -> AlertsStore {
        AlertsStore(
            alertService: alertService,
            metricService: metricService,
            now: now,
            calendar: gregorianCalendar,
            timeZone: gmtTimeZone,
            sleep: sleep,
            onReenrollmentRequired: onReenrollmentRequired,
            onSelectRule: onSelectRule
        )
    }
}
