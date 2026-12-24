// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("AppRouter & Typed Navigation")
struct AppRouterTests {
    @Test("Five compact tabs replace Now with Dashboards and expose four Explore destinations")
    func tabMetadataMatchesMockups() {
        let tabs = ObserveTab.allCases
        #expect(tabs == [.dashboards, .issues, .logs, .metrics, .traces])
        #expect(tabs.map(\.title) == ["Dashboards", "Issues", "Logs", "Metrics", "Traces"])
        #expect(ObserveTab.dashboards.systemImage == "rectangle.grid.2x2")
        #expect(ObserveTab.exploreTabs == [.issues, .logs, .metrics, .traces])

        let symbols = tabs.map(\.systemImage)
        #expect(Set(symbols).count == tabs.count)
        #expect(symbols.allSatisfy { !$0.isEmpty })
        #expect(tabs.allSatisfy { !$0.subtitle.isEmpty })
    }

    @Test("Each tab preserves its own navigation stack independently across tab switches")
    @MainActor
    func perTabStacksArePreservedAcrossTabSwitches() {
        let router = AppRouter()
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == .builtInOnCall)

        let logScope = LogScope(
            timeRange: .last1Hour,
            query: "timeout",
            levels: [.error, .fatal],
            service: "checkout-api",
            environment: "prod",
            attributes: ["region": "lhr"],
            traceID: "trace-abc",
            issueGroupID: "grp-1"
        )

        router.openAlertDetail(ruleID: "api.latency.p99", timeRange: .last1Hour)
        router.openIssueDetail(groupID: "grp-1", timeRange: .last6Hours)
        router.openScopedLogs(logScope)
        router.openMetricsQuery(metricName: "api.latency", timeRange: .last24Hours)
        router.openTrace(traceID: "trace-abc", timeRange: .last15Minutes)

        // Switch tabs repeatedly without altering pushed paths.
        router.selectedTab = .dashboards
        router.selectedTab = .logs
        router.selectedTab = .issues
        router.selectedTab = .metrics
        router.selectedTab = .traces
        router.selectedTab = .dashboards

        #expect(router.selectedTab == .dashboards)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "api.latency.p99", timeRange: .last1Hour)])
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-1", timeRange: .last6Hours)])
        #expect(router.logsPath == [.scoped(logScope)])
        #expect(router.metricsPath == [.query(MetricScope(metricName: "api.latency", timeRange: .last24Hours))])
        #expect(router.tracesPath == [.traceDetail(traceID: "trace-abc", timeRange: .last15Minutes)])

        for tab in ObserveTab.allCases {
            #expect(router.stackDepth(for: tab) == 1)
        }
        #expect(router.hasAnyPushedRoutes)
    }

    @Test("Constructing route values reaches every destination without UI taps")
    @MainActor
    func routeValueNavigationReachesAllDestinations() {
        let router = AppRouter()
        let publishedBoard = DashboardCatalogID(source: .published, stableID: "checkout-health")

        router.openDashboard(publishedBoard)
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == publishedBoard)
        #expect(router.dashboardsPath == [.board(publishedBoard)])

        router.openAlertDetail(ruleID: "rule-42", timeRange: .last15Minutes)
        #expect(router.selectedTab == .dashboards)
        #expect(
            router.dashboardsPath == [
                .board(publishedBoard),
                .alertDetail(ruleID: "rule-42", timeRange: .last15Minutes),
            ]
        )

        router.openIssueDetail(groupID: "issue-99", timeRange: .last1Hour)
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath == [.issueDetail(groupID: "issue-99", timeRange: .last1Hour)])

        let scope = LogScope(
            timeRange: .last6Hours,
            query: "connection refused",
            levels: [.error],
            service: "billing",
            environment: "prod",
            attributes: ["host": "web-1"],
            traceID: "trace-77",
            issueGroupID: "issue-99"
        )
        router.openScopedLogs(scope)
        #expect(router.selectedTab == .logs)
        #expect(router.logsPath == [.scoped(scope)])

        let query = scope.toLogQuery(limit: 100)
        #expect(query.timeRange == .last6Hours)
        #expect(query.search == "connection refused")
        #expect(query.levels == [.error])
        #expect(query.service == "billing")
        #expect(query.environment == "prod")
        #expect(query.attributes == ["host": "web-1"])
        #expect(query.traceID == "trace-77")
        #expect(query.limit == 100)

        router.openMetricsQuery(metricName: "http.requests", timeRange: .last24Hours)
        #expect(router.selectedTab == .metrics)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "http.requests", timeRange: .last24Hours))])

        router.openTrace(traceID: "trace-77", timeRange: .last1Hour)
        #expect(router.selectedTab == .traces)
        #expect(router.tracesPath == [.traceDetail(traceID: "trace-77", timeRange: .last1Hour)])
    }

    @Test("Replacing stack supports direct deep links and avoids duplicate top routes")
    @MainActor
    func replacingStackAndDeduplication() {
        let router = AppRouter()

        router.openAlertDetail(ruleID: "rule-1", timeRange: .last1Hour)
        router.openAlertDetail(ruleID: "rule-1", timeRange: .last1Hour)
        #expect(router.dashboardsPath.count == 1)

        router.openAlertDetail(ruleID: "rule-2", timeRange: .last1Hour)
        #expect(router.dashboardsPath.count == 2)

        router.openAlertDetail(ruleID: "rule-deep-link", timeRange: .last15Minutes, replacingStack: true)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "rule-deep-link", timeRange: .last15Minutes)])

        router.resetStack(for: .dashboards)
        #expect(router.dashboardsPath.isEmpty)
        #expect(!router.hasAnyPushedRoutes)
    }

    @Test("resetAllStacks clears all five stacks, resets selected board to On call, and notifies tab changes")
    @MainActor
    func resetAllStacksAndSelectionNotification() {
        var observedTabs: [ObserveTab] = []
        let router = AppRouter(selectedTab: .dashboards) { tab in
            observedTabs.append(tab)
        }

        let localBoard = DashboardCatalogID(source: .local, stableID: "local-board-1")
        router.openDashboard(localBoard)
        router.openAlertDetail(ruleID: "r1", timeRange: .last1Hour)
        router.openIssueDetail(groupID: "g1", timeRange: .last1Hour)
        router.openScopedLogs(LogScope(timeRange: .last1Hour))
        router.openMetricsQuery(metricName: nil, timeRange: .last1Hour)
        router.openTrace(traceID: "t1", timeRange: .last1Hour)

        // Setting the already-selected tab does not re-emit a change.
        router.selectedTab = .traces
        #expect(observedTabs == [.issues, .logs, .metrics, .traces])

        router.resetAllStacks()
        #expect(!router.hasAnyPushedRoutes)
        #expect(router.selectedDashboardID == .builtInOnCall)
        for tab in ObserveTab.allCases {
            #expect(router.stackDepth(for: tab) == 0)
        }
    }

    @Test("openDashboardMetricQuery pushes on Dashboards stack while generic openMetricsQuery stays on Metrics")
    @MainActor
    func dashboardMetricQueryStaysSeparateFromGenericMetricsQuery() {
        let router = AppRouter()
        let checkoutBoard = DashboardCatalogID(source: .published, stableID: "checkout-health")

        router.openDashboard(checkoutBoard)
        router.openDashboardMetricQuery(metricName: "api.latency", timeRange: .last6Hours)
        router.openDashboardMetricQuery(metricName: "api.latency", timeRange: .last6Hours)
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == checkoutBoard)
        #expect(
            router.dashboardsPath == [
                .board(checkoutBoard),
                .metricQuery(MetricScope(metricName: "api.latency", timeRange: .last6Hours)),
            ]
        )
        #expect(router.metricsPath.isEmpty)

        router.openDashboardMetricQuery(metricName: "api.latency", timeRange: .last24Hours)
        #expect(router.dashboardsPath.count == 3)

        router.openDashboardMetricQuery(metricName: "http.requests", timeRange: .last1Hour, replacingStack: true)
        #expect(
            router.dashboardsPath == [.metricQuery(MetricScope(metricName: "http.requests", timeRange: .last1Hour))]
        )

        // Generic openMetricsQuery selects .metrics and uses metricsPath without altering dashboardsPath.
        router.openMetricsQuery(metricName: "http.requests", timeRange: .last1Hour)
        router.openMetricsQuery(metricName: "http.requests", timeRange: .last1Hour)
        #expect(router.selectedTab == .metrics)
        #expect(router.selectedDashboardID == checkoutBoard)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "http.requests", timeRange: .last1Hour))])
        #expect(
            router.dashboardsPath == [.metricQuery(MetricScope(metricName: "http.requests", timeRange: .last1Hour))]
        )
    }

    @Test("Stack resets clear dashboard metric queries and generic metrics routes independently and completely")
    @MainActor
    func dashboardMetricQueryResetBehavior() {
        let router = AppRouter()
        let checkoutBoard = DashboardCatalogID(source: .published, stableID: "checkout-health")

        router.openDashboard(checkoutBoard)
        router.openDashboardMetricQuery(metricName: "api.latency", timeRange: .last6Hours)
        router.openMetricsQuery(metricName: "api.latency", timeRange: .last6Hours)

        router.resetStack(for: .dashboards)
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.metricsPath == [.query(MetricScope(metricName: "api.latency", timeRange: .last6Hours))])

        router.openDashboardMetricQuery(metricName: "cpu.load", timeRange: .last15Minutes)
        router.resetAllStacks()
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.metricsPath.isEmpty)
        #expect(router.selectedDashboardID == .builtInOnCall)
        #expect(!router.hasAnyPushedRoutes)
    }
}
