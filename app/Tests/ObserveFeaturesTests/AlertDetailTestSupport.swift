// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

internal enum AlertDetailTestFixtures {
    static let gmtTimeZone = TimeZone(secondsFromGMT: 0)!
    static let gregorianCalendar: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = gmtTimeZone
        return calendar
    }()

    /// `2026-12-08T12:00:00Z` matching the AlertDetail.html window (`11:00` to `12:00`).
    static let fixtureNow = Date(timeIntervalSince1970: 1_796_731_200)

    static let latencyRuleID = "api-latency-p99"

    static func makeLatencyAlertState(now: Date = fixtureNow) -> AlertState {
        AlertState(
            ruleID: latencyRuleID,
            groupKey: "service=checkout-api,env=prod",
            status: .firing,
            severity: .critical,
            since: now.addingTimeInterval(-9 * 60),
            lastEvaluatedAt: now,
            lastNotifiedAt: now.addingTimeInterval(-9 * 60),
            lastValue: 1_284,
            lastMessage:
                "Metric api.latency_ms (p99) [service=checkout-api,env=prod] = 1284 breached threshold (> 800)"
        )
    }

    static func makeLatencyTransitions(now: Date = fixtureNow) -> [AlertTransition] {
        [
            AlertTransition(
                id: 10,
                ruleID: latencyRuleID,
                groupKey: "service=checkout-api,env=prod",
                transitionedAt: now.addingTimeInterval(-14 * 60),
                fromStatus: .ok,
                toStatus: .pending,
                value: 830,
                summary:
                    "Metric api.latency_ms (p99) [service=checkout-api,env=prod] = 830 breached threshold (> 800)",
                notified: false
            ),
            AlertTransition(
                id: 11,
                ruleID: latencyRuleID,
                groupKey: "service=checkout-api,env=prod",
                transitionedAt: now.addingTimeInterval(-9 * 60),
                fromStatus: .pending,
                toStatus: .firing,
                value: 1_050,
                summary:
                    "Metric api.latency_ms (p99) [service=checkout-api,env=prod] = 1050 breached threshold (> 800)",
                notified: true
            ),
        ]
    }

    static func makeLatencyAlertsSnapshot(now: Date = fixtureNow) -> AlertsSnapshot {
        AlertsSnapshot(
            states: [makeLatencyAlertState(now: now)],
            history: makeLatencyTransitions(now: now)
        )
    }

    /// Deterministic latency metric result where:
    /// - Quiet (non-breaching, `<= 800`) samples: `[410, 420, 441, 450, 460]` -> exact median `441`
    /// - Breaching (`> 800`) samples: `[820, 1050, 1284]`
    /// - Current (latest): `1284`, Peak: `1284`
    static func makeLatencyMetricResult(
        now: Date = fixtureNow,
        windowDuration: TimeInterval = 3_600,
        step: TimeInterval = 60
    ) -> MetricQueryResult {
        let offsetsMinutes: [Double] = [-55, -48, -40, -30, -20, -12, -6, 0]
        let values: [Double] = [410, 420, 441, 450, 460, 820, 1_050, 1_284]
        let points = zip(offsetsMinutes, values).map { offset, value in
            MetricPoint(
                timestamp: now.addingTimeInterval(offset * 60),
                values: ["p99": value],
                count: 10
            )
        }
        return MetricQueryResult(
            name: "api.latency_ms",
            from: now.addingTimeInterval(-windowDuration),
            to: now,
            step: step,
            series: [
                MetricSeries(
                    name: "api.latency_ms",
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "checkout-api", "env": "prod"],
                    points: points
                )
            ]
        )
    }

    static func makeCustomMetricResult(
        now: Date = fixtureNow,
        windowDuration: TimeInterval,
        step: TimeInterval,
        samples: [(offsetSeconds: TimeInterval, value: Double)]
    ) -> MetricQueryResult {
        let points = samples.map { sample in
            MetricPoint(
                timestamp: now.addingTimeInterval(sample.offsetSeconds),
                values: ["p99": sample.value],
                count: 5
            )
        }
        return MetricQueryResult(
            name: "api.latency_ms",
            from: now.addingTimeInterval(-windowDuration),
            to: now,
            step: step,
            series: [
                MetricSeries(
                    name: "api.latency_ms",
                    type: .distribution,
                    unit: "ms",
                    points: points
                )
            ]
        )
    }

    static func makeCorrelatedLogsPage(now: Date = fixtureNow, count: Int = 3, hasMore: Bool = false) -> LogPage {
        let records = (0..<count).map { index in
            LogRecord(
                recordID: Int64(index + 1),
                timestamp: now.addingTimeInterval(Double(-index * 60)),
                projectID: "proj-1",
                level: .error,
                service: "checkout-api",
                environment: "prod",
                body: "upstream timeout \(index + 1)"
            )
        }
        return LogPage(logs: records, nextCursor: hasMore ? "cur-page-\(count)" : nil, hasMore: hasMore)
    }

    static func makeCorrelatedIssues(now: Date = fixtureNow) -> [IssueGroup] {
        [
            IssueGroup(
                groupID: "issue-old",
                projectID: "proj-1",
                status: .unresolved,
                level: .fatal,
                title: "OldCrash",
                culprit: "legacy.handler",
                service: "checkout-api",
                firstSeen: now.addingTimeInterval(-10 * 3_600),
                lastSeen: now.addingTimeInterval(-60),
                eventCount: 500,
                lastEventID: "evt-old"
            ),
            IssueGroup(
                groupID: "issue-timeout",
                projectID: "proj-1",
                status: .unresolved,
                level: .error,
                title: "TimeoutError",
                culprit: "pg.query",
                service: "checkout-api",
                firstSeen: now.addingTimeInterval(-27 * 60),
                lastSeen: now.addingTimeInterval(-30),
                eventCount: 42,
                lastEventID: "evt-timeout"
            ),
        ]
    }

    static func makeCorrelatedTransactions(now: Date = fixtureNow) -> [TransactionRecord] {
        [
            TransactionRecord(
                eventID: "tx-fast",
                traceID: "trace-fast",
                spanID: "span-1",
                timestamp: now.addingTimeInterval(-10 * 60),
                projectID: "proj-1",
                name: "GET /health",
                operation: "http.server",
                status: .ok,
                durationMilliseconds: 24,
                service: "checkout-api",
                spanCount: 2
            ),
            TransactionRecord(
                eventID: "tx-slow",
                traceID: "trace-slowest",
                spanID: "span-2",
                timestamp: now.addingTimeInterval(-4 * 60),
                projectID: "proj-1",
                name: "POST /checkout",
                operation: "http.server",
                status: .deadlineExceeded,
                durationMilliseconds: 1_284,
                service: "checkout-api",
                spanCount: 9
            ),
            TransactionRecord(
                eventID: "tx-medium",
                traceID: "trace-medium",
                spanID: "span-3",
                timestamp: now.addingTimeInterval(-7 * 60),
                projectID: "proj-1",
                name: "POST /cart",
                operation: "http.server",
                status: .ok,
                durationMilliseconds: 412,
                service: "checkout-api",
                spanCount: 5
            ),
        ]
    }

    @MainActor
    static func makeStore(
        ruleID: String = latencyRuleID,
        initialTimeRange: TimeRange = .last1Hour,
        alertService: any AlertService = FakeAlertService(response: .success(makeLatencyAlertsSnapshot())),
        metricService: any MetricService = FakeMetricService(
            metricQueryResponse: .success(makeLatencyMetricResult())
        ),
        logService: any LogService = FakeLogService(response: .success(makeCorrelatedLogsPage())),
        issueService: any IssueService = FakeIssueService(
            issuesResponse: .success(makeCorrelatedIssues())
        ),
        traceService: any TraceService = FakeTraceService(
            transactionsResponse: .success(makeCorrelatedTransactions())
        ),
        now: @escaping ObserveClock = { fixtureNow },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onOpenLogs: (@MainActor (LogScope) -> Void)? = nil,
        onOpenIssue: (@MainActor (String, TimeRange) -> Void)? = nil,
        onOpenTrace: (@MainActor (String, TimeRange) -> Void)? = nil
    ) -> AlertDetailStore {
        AlertDetailStore(
            ruleID: ruleID,
            initialTimeRange: initialTimeRange,
            alertService: alertService,
            metricService: metricService,
            logService: logService,
            issueService: issueService,
            traceService: traceService,
            now: now,
            calendar: gregorianCalendar,
            timeZone: gmtTimeZone,
            onReenrollmentRequired: onReenrollmentRequired,
            onOpenLogs: onOpenLogs,
            onOpenIssue: onOpenIssue,
            onOpenTrace: onOpenTrace
        )
    }
}

extension AlertDetailTestFixtures {
    @MainActor
    static func waitUntil(
        timeoutIterations: Int = 200,
        _ condition: @MainActor () -> Bool
    ) async {
        for _ in 0..<timeoutIterations {
            if condition() {
                return
            }
            await Task.yield()
            if condition() {
                return
            }
            try? await Task.sleep(for: .milliseconds(5))
        }
    }
}
