// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("AlertDetailStore — Grouped Routing & Window Escalation")
@MainActor
struct AlertDetailStoreEscalationTests {
    private let now = AlertDetailTestFixtures.fixtureNow

    @Test("Tapping a lower-priority grouped rule card on Now opens that exact group instance in AlertDetail")
    func groupedAlertCardOpensExactGroupInstance() async throws {
        let firingNodeB = AlertState(
            ruleID: "disk-usage",
            groupKey: "server_id=node-b",
            status: .firing,
            severity: .critical,
            since: now.addingTimeInterval(-300),
            lastEvaluatedAt: now,
            lastValue: 95,
            lastMessage: "Metric host.disk_pct (avg) [server_id=node-b] = 95 breached threshold (> 90)"
        )
        let pendingNodeA = AlertState(
            ruleID: "disk-usage",
            groupKey: "server_id=node-a",
            status: .pending,
            severity: .warning,
            since: now.addingTimeInterval(-60),
            lastEvaluatedAt: now,
            lastValue: 91,
            lastMessage: "Metric host.disk_pct (avg) [server_id=node-a] = 91 breached threshold (> 90)"
        )
        let snapshot = AlertsSnapshot(states: [firingNodeB, pendingNodeA], history: [])
        let alertService = FakeAlertService(response: .success(snapshot))
        let router = AppRouter()
        let nowStore = AlertsStore(
            alertService: alertService,
            metricService: FakeMetricService(),
            now: { self.now },
            calendar: AlertDetailTestFixtures.gregorianCalendar,
            timeZone: AlertDetailTestFixtures.gmtTimeZone,
            onSelectRule: { ruleID, timeRange in
                router.openAlertDetail(ruleID: ruleID, timeRange: timeRange)
            }
        )

        await nowStore.refresh()
        let pendingItem = try #require(nowStore.pendingRules.first)
        nowStore.selectRule(pendingItem)

        guard case .alertDetail(let routedRuleID, let routedRange) = router.dashboardsPath.last else {
            Issue.record("Expected alertDetail route on Dashboards path")
            return
        }

        let detailStore = AlertDetailTestFixtures.makeStore(
            ruleID: routedRuleID,
            initialTimeRange: routedRange,
            alertService: alertService
        )
        await detailStore.load()

        #expect(detailStore.ruleState.value?.groupKey == "server_id=node-a")
        #expect(detailStore.ruleState.value?.status == .pending)
    }

    @Test("Slowest trace escalates min_ms when more than one page of newer transactions exists")
    func slowestTraceEscalatesBeyondNewestPage() async {
        let pageSize = AlertDetailStore.defaultCorrelatedTransactionsLimit
        var allTransactions: [TransactionRecord] = []
        for index in 0..<(pageSize + 5) {
            allTransactions.append(
                TransactionRecord(
                    eventID: "tx-recent-\(index)",
                    traceID: "trace-recent-\(index)",
                    spanID: "span-\(index)",
                    timestamp: now.addingTimeInterval(Double(-index)),
                    projectID: "proj-1",
                    name: "GET /items",
                    durationMilliseconds: 900,
                    service: "checkout-api",
                    spanCount: 3
                )
            )
        }
        allTransactions.append(
            TransactionRecord(
                eventID: "tx-oldest-slowest",
                traceID: "trace-10s-spike",
                spanID: "span-spike",
                timestamp: now.addingTimeInterval(-3_000),
                projectID: "proj-1",
                name: "POST /checkout",
                durationMilliseconds: 10_000,
                service: "checkout-api",
                spanCount: 12
            )
        )

        let traceService = FakeTraceService()
        let ordered = allTransactions.sorted { $0.timestamp > $1.timestamp }
        traceService.setTransactionsHandler { query in
            let minMs = query.minimumDurationMilliseconds ?? 0
            let limit = query.limit ?? 100
            return Array(ordered.filter { $0.durationMilliseconds >= minMs }.prefix(limit))
        }

        let store = AlertDetailTestFixtures.makeStore(traceService: traceService)
        await store.load()

        #expect(store.slowestTrace.value??.traceID == "trace-10s-spike")
        #expect(store.slowestTrace.value??.durationMilliseconds == 10_000)
        #expect(traceService.fetchTransactionsCallCount == 2)
    }

    @Test("Slowest trace escalation preserves sub-microsecond precision using nextUp")
    func slowestTraceEscalationPreservesSubMicrosecondPrecision() async {
        let pageSize = AlertDetailStore.defaultCorrelatedTransactionsLimit
        var allTransactions: [TransactionRecord] = []
        for index in 0..<pageSize {
            allTransactions.append(
                TransactionRecord(
                    eventID: "tx-base-\(index)",
                    traceID: "trace-base-\(index)",
                    spanID: "span-\(index)",
                    timestamp: now.addingTimeInterval(Double(-index)),
                    projectID: "proj-1",
                    name: "GET /items",
                    durationMilliseconds: 900.0,
                    service: "checkout-api",
                    spanCount: 2
                )
            )
        }
        allTransactions.append(
            TransactionRecord(
                eventID: "tx-sub-micro-slower",
                traceID: "trace-900-0005",
                spanID: "span-slower",
                timestamp: now.addingTimeInterval(-2_000),
                projectID: "proj-1",
                name: "POST /checkout",
                durationMilliseconds: 900.0005,
                service: "checkout-api",
                spanCount: 4
            )
        )

        let traceService = FakeTraceService()
        let ordered = allTransactions.sorted { $0.timestamp > $1.timestamp }
        traceService.setTransactionsHandler { query in
            let minMs = query.minimumDurationMilliseconds ?? 0
            let limit = query.limit ?? 100
            return Array(ordered.filter { $0.durationMilliseconds >= minMs }.prefix(limit))
        }

        let store = AlertDetailTestFixtures.makeStore(traceService: traceService)
        await store.load()

        #expect(store.slowestTrace.value??.traceID == "trace-900-0005")
        #expect(store.slowestTrace.value??.durationMilliseconds == 900.0005)
        #expect(traceService.fetchTransactionsCallCount == 2)
    }

    @Test("Correlated issue widens query limit when initial page truncates active window issues")
    func correlatedIssueWidensLimitOnTruncatedPage() async {
        let initialLimit = AlertDetailStore.defaultCorrelatedIssuesLimit
        var allIssues: [IssueGroup] = []
        for index in 0..<(initialLimit + 10) {
            allIssues.append(
                IssueGroup(
                    groupID: "legacy-active-\(index)",
                    projectID: "proj-1",
                    status: .unresolved,
                    level: .error,
                    title: "LegacyError \(index)",
                    service: "checkout-api",
                    firstSeen: now.addingTimeInterval(-48 * 3_600),
                    lastSeen: now.addingTimeInterval(Double(-index * 10)),
                    eventCount: 20,
                    lastEventID: "evt-\(index)"
                )
            )
        }
        allIssues.append(
            IssueGroup(
                groupID: "issue-newly-introduced",
                projectID: "proj-1",
                status: .unresolved,
                level: .error,
                title: "NewlyIntroducedTimeout",
                culprit: "pg.query",
                service: "checkout-api",
                firstSeen: now.addingTimeInterval(-45 * 60),
                lastSeen: now.addingTimeInterval(-45 * 60),
                eventCount: 5,
                lastEventID: "evt-new"
            )
        )

        let issueService = FakeIssueService()
        let ordered = allIssues.sorted { $0.lastSeen > $1.lastSeen }
        issueService.setIssuesHandler { query in
            let limit = query.limit ?? 100
            return Array(ordered.prefix(limit))
        }

        let store = AlertDetailTestFixtures.makeStore(issueService: issueService)
        await store.load()

        #expect(store.correlatedIssue.value??.groupID == "issue-newly-introduced")
        #expect(issueService.fetchIssuesCallCount == 2)
    }
}
