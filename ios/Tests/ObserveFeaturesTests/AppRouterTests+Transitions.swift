// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

private struct TabTransitionSnapshot: Equatable {
    let tab: ObserveTab
    let depth: Int
    let boardID: DashboardCatalogID
}

extension AppRouterTests {
    @Test("Cross-tab route transitions prepare destination path and board before exposing selectedTab")
    @MainActor
    func crossTabTransitionsCommitPathBeforeTabSelection() {
        var observedSnapshots: [TabTransitionSnapshot] = []
        let router = AppRouter(selectedTab: .dashboards)
        let checkoutBoard = DashboardCatalogID(source: .published, stableID: "checkout-health")
        let infraBoard = DashboardCatalogID(source: .local, stableID: "local-infra")

        router.setOnTabSelected { [weak router] newTab in
            guard let router else { return }
            observedSnapshots.append(
                TabTransitionSnapshot(
                    tab: newTab,
                    depth: router.stackDepth(for: newTab),
                    boardID: router.selectedDashboardID
                )
            )
        }

        // Dashboards -> Issues -> Logs -> Metrics -> Traces
        router.openIssueDetail(groupID: "grp-1", timeRange: .last1Hour)
        let scope = LogScope(timeRange: .last1Hour, service: "checkout")
        router.openScopedLogs(scope)
        router.openMetricsQuery(metricName: "http.latency", timeRange: .last6Hours)
        router.openTrace(traceID: "trace-1", timeRange: .last15Minutes)

        #expect(
            observedSnapshots.map(\.tab) == [.issues, .logs, .metrics, .traces]
        )
        #expect(observedSnapshots.allSatisfy { $0.depth == 1 })

        // Traces -> Dashboards via openDashboard: boardID and dashboardsPath ready before tab flip.
        router.openDashboard(checkoutBoard)
        #expect(observedSnapshots.last == TabTransitionSnapshot(tab: .dashboards, depth: 1, boardID: checkoutBoard))

        // Dashboards -> Issues -> Dashboards via openAlertDetail and openDashboardMetricQuery
        router.applySidebarSelection(.explore(.issues))
        router.openAlertDetail(ruleID: "rule-9", timeRange: .last1Hour)
        #expect(observedSnapshots.last == TabTransitionSnapshot(tab: .dashboards, depth: 2, boardID: checkoutBoard))

        router.applySidebarSelection(.explore(.metrics))
        router.openDashboardMetricQuery(metricName: "checkout.p99", timeRange: .last1Hour)
        #expect(observedSnapshots.last == TabTransitionSnapshot(tab: .dashboards, depth: 3, boardID: checkoutBoard))

        // Dashboards -> Traces -> selectDashboard(differentBoard): previous board stack cleared BEFORE flip.
        router.applySidebarSelection(.explore(.traces))
        router.selectDashboard(infraBoard)
        #expect(observedSnapshots.last == TabTransitionSnapshot(tab: .dashboards, depth: 0, boardID: infraBoard))
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-1", timeRange: .last1Hour)])
        #expect(router.logsPath == [.scoped(scope)])
        #expect(router.metricsPath == [.query(MetricScope(metricName: "http.latency", timeRange: .last6Hours))])
        #expect(router.tracesPath == [.traceDetail(traceID: "trace-1", timeRange: .last15Minutes)])
    }

    @Test("Repeated intents deduplicate across every route method and replacingStack replaces atomically")
    @MainActor
    func repeatedIntentsDeduplicateAcrossAllRoutes() {
        let router = AppRouter()
        let boardID = DashboardCatalogID(source: .published, stableID: "edge-health")
        let scope = LogScope(timeRange: .last1Hour, service: "edge")

        router.openDashboard(boardID)
        router.openDashboard(boardID)
        #expect(router.dashboardsPath == [.board(boardID)])

        router.openAlertDetail(ruleID: "edge/5xx", timeRange: .last1Hour)
        router.openAlertDetail(ruleID: "edge/5xx", timeRange: .last1Hour)
        #expect(router.dashboardsPath == [.board(boardID), .alertDetail(ruleID: "edge/5xx", timeRange: .last1Hour)])

        router.openIssueDetail(groupID: "grp-1", timeRange: .last1Hour)
        router.openIssueDetail(groupID: "grp-1", timeRange: .last1Hour)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-1", timeRange: .last1Hour)])

        router.openScopedLogs(scope)
        router.openScopedLogs(scope)
        #expect(router.logsPath == [.scoped(scope)])

        router.openMetricsQuery(metricName: "edge.rps", timeRange: .last1Hour)
        router.openMetricsQuery(metricName: "edge.rps", timeRange: .last1Hour)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "edge.rps", timeRange: .last1Hour))])

        router.openTrace(traceID: "tr-1", timeRange: .last1Hour)
        router.openTrace(traceID: "tr-1", timeRange: .last1Hour)
        #expect(router.tracesPath == [.traceDetail(traceID: "tr-1", timeRange: .last1Hour)])

        router.openMetricsQuery(metricName: "edge.errors", timeRange: .last15Minutes, replacingStack: true)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "edge.errors", timeRange: .last15Minutes))])
    }

    @Test("popTopRoute pops exactly one route on the target tab without touching independent tab stacks")
    @MainActor
    func popTopRoutePopsOneStepPerTab() {
        let router = AppRouter()

        router.openAlertDetail(ruleID: "rule-1", timeRange: .last1Hour)
        router.openAlertDetail(ruleID: "rule-2", timeRange: .last1Hour)
        router.openMetricsQuery(metricName: "cpu.load", timeRange: .last1Hour)
        router.openMetricsQuery(metricName: "mem.used", timeRange: .last1Hour)

        #expect(router.selectedTab == .metrics)
        #expect(router.popTopRoute())
        #expect(router.metricsPath == [.query(MetricScope(metricName: "cpu.load", timeRange: .last1Hour))])
        #expect(router.dashboardsPath.count == 2)

        #expect(router.popTopRoute())
        #expect(router.metricsPath.isEmpty)
        #expect(!router.popTopRoute())
        #expect(router.dashboardsPath.count == 2)

        #expect(router.popTopRoute(for: .dashboards))
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "rule-1", timeRange: .last1Hour)])
    }

    @Test("Regular detail path projection pops one route on Back and rejects cross-tab route mismatches")
    @MainActor
    func regularDetailPathProjectionAndCrossTabIsolation() {
        let router = AppRouter()

        router.openAlertDetail(ruleID: "rule-1", timeRange: .last1Hour)
        router.openAlertDetail(ruleID: "rule-2", timeRange: .last1Hour)
        router.openMetricsQuery(metricName: "cpu.load", timeRange: .last1Hour)
        #expect(router.selectedTab == .metrics)
        #expect(router.lastTransitionChangedTab)

        router.openMetricsQuery(metricName: "mem.used", timeRange: .last1Hour)
        #expect(!router.lastTransitionChangedTab)
        #expect(
            router.regularDetailPath == [
                .metric(.query(MetricScope(metricName: "cpu.load", timeRange: .last1Hour))),
                .metric(.query(MetricScope(metricName: "mem.used", timeRange: .last1Hour))),
            ]
        )

        // Single-step Back pop removes only the top route on the active tab.
        router.applyRegularDetailPath(Array(router.regularDetailPath.dropLast()))
        #expect(!router.lastTransitionChangedTab)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "cpu.load", timeRange: .last1Hour))])
        #expect(router.dashboardsPath.count == 2)

        // Stale cross-tab callback containing a DashboardRoute while on Metrics is rejected.
        router.applyRegularDetailPath([.dashboard(.alertDetail(ruleID: "rule-1", timeRange: .last1Hour))])
        #expect(router.metricsPath == [.query(MetricScope(metricName: "cpu.load", timeRange: .last1Hour))])
        #expect(router.dashboardsPath.count == 2)

        // Empty path pops the remaining active-tab route without touching other tabs.
        router.applyRegularDetailPath([])
        #expect(router.metricsPath.isEmpty)
        #expect(router.dashboardsPath.count == 2)
    }

    @Test("resetAllStacks advances resetGeneration monotonically and leaves no residual state across rapid cycles")
    @MainActor
    func resetGenerationAndResetVsTransitionOrdering() {
        let router = AppRouter()
        let initialGeneration = router.resetGeneration

        for index in 0..<25 {
            router.openDashboard(DashboardCatalogID(source: .published, stableID: "board-\(index)"))
            router.openAlertDetail(ruleID: "rule-\(index)", timeRange: .last1Hour)
            router.openIssueDetail(groupID: "grp-\(index)", timeRange: .last1Hour)
            router.openScopedLogs(LogScope(timeRange: .last1Hour, service: "svc-\(index)"))
            router.openMetricsQuery(metricName: "m.\(index)", timeRange: .last1Hour)
            router.openTrace(traceID: "tr-\(index)", timeRange: .last1Hour)

            router.resetAllStacks()
            #expect(router.resetGeneration == initialGeneration + UInt64(index + 1))
            #expect(!router.hasAnyPushedRoutes)
            #expect(router.selectedDashboardID == .builtInOnCall)
        }
    }
}
