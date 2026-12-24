// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

extension ShowcaseOperationsBoard {
    private struct EndpointTransactionSpec {
        let name: String
        let durations: [Double]
        let firstStatus: SpanStatus
    }

    static func makeAlertStatusEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.alertStatus),
            title: "Alert Status",
            span: span
        )
        let snapshot = makeSharedAlertSnapshot()
        let filter = DashboardAlertFilter(ruleset: nil, states: [], limit: nil)
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .alerts(snapshot: snapshot, filteredStates: snapshot.states, filter: filter)
        )
    }

    static func makeAlertListEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.alertList),
            title: "Active Alert Rules",
            span: span,
            limit: 4
        )
        let snapshot = makeSharedAlertSnapshot()
        let filter = DashboardAlertFilter(ruleset: nil, states: [], limit: 4)
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .alerts(snapshot: snapshot, filteredStates: snapshot.states, filter: filter)
        )
    }

    static func makeIssueListEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.issueList),
            title: "Top Unresolved Issues",
            span: span,
            status: .unresolved,
            orderBy: .events,
            limit: 3
        )
        let sparklines: [String: IssueSparklineState] = [
            "iss-stripe-timeout": makeIssueSparkline([4, 6, 8, 12, 24, 38, 32, 24]),
            "iss-redis-pool": makeIssueSparkline([2, 3, 5, 9, 14, 16, 9, 6]),
            "iss-cart-conflict": makeIssueSparkline([4, 3, 4, 5, 3, 4, 3, 3]),
        ]
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .issues(
                issues: makeSampleIssues(),
                projection: DashboardIssueProjection(orderBy: .events, limit: 3)
            ),
            issueSparklines: sparklines
        )
    }

    static func makeTransactionsEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let now = Factory.referenceNow
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.transactions),
            title: "Slowest Endpoints",
            span: span,
            limit: 4
        )
        let specs = [
            EndpointTransactionSpec(
                name: "POST /v2/payments/capture", durations: [248, 266, 214, 282, 238], firstStatus: .internalError),
            EndpointTransactionSpec(
                name: "POST /v2/checkout", durations: [148, 164, 136, 178, 152], firstStatus: .ok),
            EndpointTransactionSpec(
                name: "GET /v2/catalog/search", durations: [72, 84, 68, 91, 76], firstStatus: .ok),
            EndpointTransactionSpec(
                name: "POST /v2/auth/token", durations: [38, 44, 36, 49, 41], firstStatus: .ok),
        ]
        var records: [TransactionRecord] = []
        var counter = 1
        for spec in specs {
            for (index, duration) in spec.durations.enumerated() {
                records.append(
                    TransactionRecord(
                        eventID: "tx-\(counter)",
                        traceID: String(format: "tr%06x", counter),
                        spanID: String(format: "sp%04x", counter),
                        timestamp: now.addingTimeInterval(Double(-(index * 90 + 30))),
                        projectID: "observe-prod",
                        name: spec.name,
                        operation: "http.server",
                        status: index == 0 ? spec.firstStatus : .ok,
                        durationMilliseconds: duration,
                        service: "checkout-api",
                        spanCount: 6
                    )
                )
                counter += 1
            }
        }
        return ShowcaseWidgetEntry(widget: widget, data: .transactions(records))
    }

    static func makeSessionHealthEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let bucketHour = Factory.referenceNow.addingTimeInterval(-3_600)
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.sessionHealth),
            title: "iOS Release Health",
            span: span,
            project: "observe-ios",
            environment: "prod",
            limit: 3
        )
        let rollups = [
            SessionRollup(
                projectID: "observe-ios", bucketHour: bucketHour, release: "4.18.2", environment: "prod",
                total: 18_420, ok: 18_398, errored: 8, crashed: 14, abnormal: 0, crashFreeRate: 0.99924
            ),
            SessionRollup(
                projectID: "observe-ios", bucketHour: bucketHour, release: "4.18.1", environment: "prod",
                total: 9_640, ok: 9_612, errored: 12, crashed: 16, abnormal: 0, crashFreeRate: 0.99834
            ),
            SessionRollup(
                projectID: "observe-ios", bucketHour: bucketHour, release: "4.17.9", environment: "prod",
                total: 3_110, ok: 3_086, errored: 11, crashed: 12, abnormal: 1, crashFreeRate: 0.99614
            ),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .sessions(rollups))
    }

    private static func makeSharedAlertSnapshot() -> AlertsSnapshot {
        let now = Factory.referenceNow
        let states = [
            AlertState(
                ruleID: "checkout/p99-latency", groupKey: "region=us-east", status: .firing, severity: .critical,
                since: now.addingTimeInterval(-780), lastEvaluatedAt: now.addingTimeInterval(-15),
                lastValue: 266.0, lastMessage: "p99 latency 266ms exceeded 250ms threshold"
            ),
            AlertState(
                ruleID: "payments/stripe-5xx", groupKey: "provider=stripe", status: .firing, severity: .warning,
                since: now.addingTimeInterval(-420), lastEvaluatedAt: now.addingTimeInterval(-15),
                lastValue: 1.74, lastMessage: "Error rate 1.74% above 1.0% warning budget"
            ),
            AlertState(
                ruleID: "edge/pool-saturation", groupKey: "cluster=prod", status: .pending, severity: .warning,
                since: now.addingTimeInterval(-180), lastEvaluatedAt: now.addingTimeInterval(-15),
                lastValue: 82.4, lastMessage: "Pending 2m evaluation window"
            ),
            AlertState(
                ruleID: "checkout/availability-slo", status: .ok, severity: .info,
                since: now.addingTimeInterval(-28_800), lastEvaluatedAt: now.addingTimeInterval(-15),
                lastValue: 99.94, lastMessage: "Availability healthy at 99.94%"
            ),
            AlertState(
                ruleID: "auth/token-signing", status: .ok, severity: .info,
                since: now.addingTimeInterval(-43_200), lastEvaluatedAt: now.addingTimeInterval(-15), lastValue: 0.02
            ),
            AlertState(
                ruleID: "inventory/sync-lag", status: .ok, severity: .info,
                since: now.addingTimeInterval(-54_000), lastEvaluatedAt: now.addingTimeInterval(-15), lastValue: 12.0
            ),
        ]
        return AlertsSnapshot(states: states, history: [])
    }

    private static func makeSampleIssues() -> [IssueGroup] {
        let now = Factory.referenceNow
        return [
            IssueGroup(
                groupID: "iss-stripe-timeout", projectID: "observe-prod", status: .unresolved, level: .error,
                title: "StripeTimeoutError: capture timed out after 5000ms",
                culprit: "payments/stripe_client.go:184", service: "payments",
                firstSeen: now.addingTimeInterval(-14_400), lastSeen: now.addingTimeInterval(-95),
                eventCount: 148, lastEventID: "evt-901", lastRelease: "v4.18.2", lastEnvironment: "prod"
            ),
            IssueGroup(
                groupID: "iss-redis-pool", projectID: "observe-prod", status: .unresolved, level: .warning,
                title: "RedisPoolExhausted: acquire exceeded 250ms budget",
                culprit: "checkout/session_cache.go:92", service: "checkout-api",
                firstSeen: now.addingTimeInterval(-7_200), lastSeen: now.addingTimeInterval(-240),
                eventCount: 64, lastEventID: "evt-902", lastRelease: "v4.18.2", lastEnvironment: "prod"
            ),
            IssueGroup(
                groupID: "iss-cart-conflict", projectID: "observe-prod", status: .unresolved, level: .warning,
                title: "CartVersionConflict: optimistic lock retry limit",
                culprit: "checkout/cart_store.go:211", service: "checkout-api",
                firstSeen: now.addingTimeInterval(-28_800), lastSeen: now.addingTimeInterval(-620),
                eventCount: 29, lastEventID: "evt-903", lastRelease: "v4.18.1", lastEnvironment: "prod"
            ),
        ]
    }

    private static func makeIssueSparkline(_ values: [Double]) -> IssueSparklineState {
        let now = Factory.referenceNow
        let start = now.addingTimeInterval(-86_400)
        let points = values.enumerated().map { index, value in
            ObserveChartPoint(timestamp: start.addingTimeInterval(Double(index) * 10_800), value: value)
        }
        return .loaded(
            IssueSparklineSeries(points: points, timeRange: start...now, totalEventsIn24Hours: Int(values.reduce(0, +)))
        )
    }
}
