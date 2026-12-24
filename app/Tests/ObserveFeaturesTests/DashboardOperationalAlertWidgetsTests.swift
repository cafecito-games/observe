// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Dashboard Operational Widgets — Alert Status & Alert List")
struct DashboardOperationalAlertWidgetsTests {
    static let baseNow = Date(timeIntervalSince1970: 1_765_324_800)

    @Test("alert_status applies exact ruleset/ prefix boundaries and excludes unqualified rules when scoped")
    func alertStatusRulesetBoundariesAndCounts() {
        let snapshot = AlertsSnapshot(
            states: [
                makeAlert(ruleID: "checkout/p99-high", status: .firing, severity: .critical, sinceOffset: -600),
                makeAlert(ruleID: "checkout/err-rate", status: .firing, severity: .warning, sinceOffset: -300),
                makeAlert(ruleID: "checkout/queue-lag", status: .pending, severity: .warning, sinceOffset: -120),
                makeAlert(ruleID: "checkout/healthcheck", status: .ok, severity: .info, sinceOffset: -3_600),
                makeAlert(ruleID: "checkout-api/p99-high", status: .firing, severity: .critical, sinceOffset: -900),
                makeAlert(ruleID: "checkout", status: .firing, severity: .critical, sinceOffset: -900),
                makeAlert(ruleID: "unqualified-cpu", status: .firing, severity: .critical, sinceOffset: -900),
            ],
            history: []
        )

        let scoped = DashboardAlertStatusPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "checkout")
        )
        #expect(scoped.counts == NowSummaryCounts(firing: 2, pending: 1, healthy: 1))
        #expect(scoped.criticalFiringCount == 1 && scoped.warningFiringCount == 1)
        #expect(scoped.cardSeverity == .critical && scoped.subtitle == "ruleset: checkout")
        #expect(scoped.headerStatus.label == "2 FIRING")
        #expect(scoped.accessibilityValue.contains("2 firing (1 critical, 1 warning)"))
        #expect(scoped.accessibilityValue.contains("1 pending, 1 healthy"))

        let unscoped = DashboardAlertStatusPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: nil)
        )
        #expect(unscoped.counts == NowSummaryCounts(firing: 5, pending: 1, healthy: 1))

        let emptyScoped = DashboardAlertStatusPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "payments")
        )
        #expect(emptyScoped.isEmpty && emptyScoped.headerStatus.label == "NO RULES")
        #expect(emptyScoped.emptySubtitle.contains("payments"))
    }

    @Test("alert_list orders firing -> pending -> ok, severity desc, since asc, stable ID asc, before limit")
    func alertListDeterministicOrderingAndPostSortLimit() {
        let snapshot = makeOrderingSnapshot()
        let full = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "ops", states: [], limit: nil),
            now: Self.baseNow
        )
        #expect(
            full.rows.map(\.id) == [
                "ops/fire-crit-oldest",
                "ops/fire-crit-tie:region=eu-west",
                "ops/fire-crit-tie:region=us-west",
                "ops/fire-warn-old",
                "ops/fire-warn-new",
                "ops/pending-crit",
                "ops/pending-info",
                "ops/ok-rule",
            ]
        )
        #expect(!full.isTruncated && full.truncationCaption == nil)

        let limited = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "ops", states: [], limit: 3),
            now: Self.baseNow
        )
        #expect(
            limited.rows.map(\.id) == [
                "ops/fire-crit-oldest",
                "ops/fire-crit-tie:region=eu-west",
                "ops/fire-crit-tie:region=us-west",
            ]
        )
        #expect(limited.isTruncated && limited.totalMatchingCount == 8)
        #expect(limited.truncationCaption == "Showing 3 of 8 matching alerts")

        let pendingOnly = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "ops", states: [.pending], limit: nil),
            now: Self.baseNow
        )
        #expect(pendingOnly.rows.map(\.id) == ["ops/pending-crit", "ops/pending-info"])
        #expect(pendingOnly.cardSeverity == .warning && pendingOnly.headerStatus.label == "2 PENDING")
    }

    @Test("alert_list displays raw value, message, and duration without parsing message text as authority")
    func alertListTreatsStructuredFieldsAsSoleAuthority() {
        let snapshot = AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: "checkout/latency",
                    groupKey: "service=checkout-api",
                    status: .firing,
                    severity: .critical,
                    since: Self.baseNow.addingTimeInterval(-720),
                    lastEvaluatedAt: Self.baseNow,
                    lastValue: 1_284,
                    lastMessage: "OK: severity=info Metric fake.metric (p99) = 0 (threshold > 9999)"
                ),
                AlertState(
                    ruleID: "checkout/nonfinite",
                    status: .pending,
                    severity: .warning,
                    since: Self.baseNow.addingTimeInterval(-45),
                    lastEvaluatedAt: Self.baseNow,
                    lastValue: .nan,
                    lastMessage: "   "
                ),
            ],
            history: []
        )

        let presentation = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "checkout"),
            now: Self.baseNow
        )
        #expect(presentation.rows.count == 2)

        let first = presentation.rows[0]
        #expect(first.status == .firing && first.severity == .critical)
        #expect(first.statusBadgeLabel == "FIRING" && first.severityLabel == "CRITICAL")
        #expect(first.formattedLastValue == "1,284" && first.durationLabel == "12m")
        #expect(first.rawMessage == "OK: severity=info Metric fake.metric (p99) = 0 (threshold > 9999)")
        #expect(first.accessibilityLabel.contains("critical severity"))
        #expect(first.accessibilityLabel.contains("firing for 12m"))

        let second = presentation.rows[1]
        #expect(second.formattedLastValue == nil && second.rawMessage == nil && second.durationLabel == "45s")
    }

    @Test("alert_list active-only filter shows healthy empty state when matching rules are all ok")
    func alertListHealthyEmptyStateCopy() {
        let snapshot = AlertsSnapshot(
            states: [
                makeAlert(ruleID: "checkout/ok-1", status: .ok, severity: .info, sinceOffset: -3_600),
                makeAlert(ruleID: "checkout/ok-2", status: .ok, severity: .info, sinceOffset: -3_600),
            ],
            history: []
        )

        let presentation = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "checkout", states: [.firing, .pending]),
            now: Self.baseNow
        )
        #expect(presentation.isEmpty && presentation.emptyTitle == "No active alerts")
        #expect(presentation.emptySubtitle.contains("2 matching rules"))
        #expect(presentation.cardSeverity == .healthy && presentation.headerStatus.label == "ALL OK")
    }

    @Test("Alert widgets share one DashboardStore snapshot and tap routes to Alert Detail with active board range")
    @MainActor
    func sharedSnapshotAndAlertDetailNavigation() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        services.alerts.setResponse(
            .success(
                AlertsSnapshot(
                    states: [
                        makeAlert(ruleID: "checkout/high-p99", status: .firing, severity: .critical, sinceOffset: -300),
                        makeAlert(ruleID: "payments/slow-db", status: .pending, severity: .warning, sinceOffset: -60),
                    ],
                    history: []
                )
            )
        )

        let document = makeDualAlertBoard()
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        await store.refresh()
        #expect(services.alerts.fetchAlertsCallCount == 1)

        let router = AppRouter(selectedTab: .issues)
        router.issuesPath = [.issueDetail(groupID: "existing-issue", timeRange: .last24Hours)]
        let navigation = DashboardNavigationActions(router: router)
        navigation.openAlertDetail?("checkout/high-p99", .last6Hours)

        #expect(router.selectedTab == .dashboards)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/high-p99", timeRange: .last6Hours)])
        #expect(router.issuesPath == [.issueDetail(groupID: "existing-issue", timeRange: .last24Hours)])
    }

    @Test("Grouped alert rows preserve composite ruleID:groupKey identity for Alert Detail resolution")
    @MainActor
    func groupedAlertRowIdentityResolvesExactInstance() {
        let usState = makeAlert(
            ruleID: "checkout/latency",
            groupKey: "region=us-west",
            status: .firing,
            severity: .critical,
            sinceOffset: -600
        )
        let euState = makeAlert(
            ruleID: "checkout/latency",
            groupKey: "region=eu-west",
            status: .pending,
            severity: .warning,
            sinceOffset: -120
        )
        let snapshot = AlertsSnapshot(states: [usState, euState], history: [])
        let presentation = DashboardAlertListPresentation.build(
            snapshot: snapshot,
            filter: DashboardAlertFilter(ruleset: "checkout"),
            now: Self.baseNow
        )

        #expect(presentation.rows.map(\.id) == ["checkout/latency:region=us-west", "checkout/latency:region=eu-west"])
        let secondaryRow = presentation.rows[1]
        let resolved = AlertDetailCalculator.resolveRuleSnapshot(ruleID: secondaryRow.id, from: snapshot)
        #expect(resolved?.state?.id == euState.id)
        #expect(resolved?.state?.groupKey == "region=eu-west")

        let router = AppRouter()
        let navigation = DashboardNavigationActions(router: router)
        navigation.openAlertDetail?(secondaryRow.id, .last6Hours)
        #expect(
            router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency:region=eu-west", timeRange: .last6Hours)]
        )
    }
}

extension DashboardOperationalAlertWidgetsTests {
    fileprivate func makeOrderingSnapshot() -> AlertsSnapshot {
        AlertsSnapshot(
            states: [
                makeAlert(ruleID: "ops/ok-rule", status: .ok, severity: .critical, sinceOffset: -7_200),
                makeAlert(ruleID: "ops/pending-info", status: .pending, severity: .info, sinceOffset: -300),
                makeAlert(ruleID: "ops/pending-crit", status: .pending, severity: .critical, sinceOffset: -60),
                makeAlert(ruleID: "ops/fire-warn-new", status: .firing, severity: .warning, sinceOffset: -60),
                makeAlert(ruleID: "ops/fire-warn-old", status: .firing, severity: .warning, sinceOffset: -600),
                makeAlert(
                    ruleID: "ops/fire-crit-tie",
                    groupKey: "region=us-west",
                    status: .firing,
                    severity: .critical,
                    sinceOffset: -300
                ),
                makeAlert(
                    ruleID: "ops/fire-crit-tie",
                    groupKey: "region=eu-west",
                    status: .firing,
                    severity: .critical,
                    sinceOffset: -300
                ),
                makeAlert(ruleID: "ops/fire-crit-oldest", status: .firing, severity: .critical, sinceOffset: -900),
            ],
            history: []
        )
    }

    fileprivate func makeDualAlertBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "ops-alerts",
            title: "Ops Alerts",
            range: "6h",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Alerts",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.alertStatus),
                                    ruleset: "checkout"
                                ),
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1),
                                    kind: .known(.alertList),
                                    ruleset: "checkout",
                                    states: [.firing, .pending]
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }

    fileprivate func makeAlert(
        ruleID: String,
        groupKey: String? = nil,
        status: AlertStatus,
        severity: AlertSeverity,
        sinceOffset: TimeInterval
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            groupKey: groupKey,
            status: status,
            severity: severity,
            since: Self.baseNow.addingTimeInterval(sinceOffset),
            lastEvaluatedAt: Self.baseNow
        )
    }
}
