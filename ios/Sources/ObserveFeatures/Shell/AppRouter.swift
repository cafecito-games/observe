// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` coordinator owning the active tab and all five independent, type-safe
/// navigation stacks so in-app taps and external deep links use the exact same route values.
@MainActor
@Observable
public final class AppRouter {
    public var selectedTab: ObserveTab {
        didSet {
            if selectedTab != oldValue {
                onTabSelected?(selectedTab)
            }
        }
    }

    public var nowPath: [NowRoute] = []
    public var issuesPath: [IssuesRoute] = []
    public var logsPath: [LogsRoute] = []
    public var metricsPath: [MetricsRoute] = []
    public var tracesPath: [TracesRoute] = []

    @ObservationIgnored
    private var onTabSelected: ((ObserveTab) -> Void)?

    public init(
        selectedTab: ObserveTab = .now,
        onTabSelected: ((ObserveTab) -> Void)? = nil
    ) {
        self.selectedTab = selectedTab
        self.onTabSelected = onTabSelected
    }

    /// Registers a callback invoked whenever ``selectedTab`` changes.
    internal func setOnTabSelected(_ handler: ((ObserveTab) -> Void)?) {
        onTabSelected = handler
    }

    /// `true` when any of the five tab navigation stacks currently has pushed routes.
    public var hasAnyPushedRoutes: Bool {
        !nowPath.isEmpty
            || !issuesPath.isEmpty
            || !logsPath.isEmpty
            || !metricsPath.isEmpty
            || !tracesPath.isEmpty
    }

    /// Returns the number of pushed routes currently preserved on `tab`'s stack.
    public func stackDepth(for tab: ObserveTab) -> Int {
        switch tab {
        case .now:
            return nowPath.count
        case .issues:
            return issuesPath.count
        case .logs:
            return logsPath.count
        case .metrics:
            return metricsPath.count
        case .traces:
            return tracesPath.count
        }
    }

    /// Navigates to an alert rule detail screen on the **Now** stack.
    public func openAlertDetail(
        ruleID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = NowRoute.alertDetail(ruleID: ruleID, timeRange: timeRange)
        selectedTab = .now
        apply(route, to: &nowPath, replacingStack: replacingStack)
    }

    /// Navigates to an issue group detail screen on the **Issues** stack.
    public func openIssueDetail(
        groupID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = IssuesRoute.issueDetail(groupID: groupID, timeRange: timeRange)
        selectedTab = .issues
        apply(route, to: &issuesPath, replacingStack: replacingStack)
    }

    /// Navigates to a scoped log query view on the **Logs** stack.
    public func openScopedLogs(
        _ scope: LogScope,
        replacingStack: Bool = false
    ) {
        let route = LogsRoute.scoped(scope)
        selectedTab = .logs
        apply(route, to: &logsPath, replacingStack: replacingStack)
    }

    /// Navigates to a metric query screen on the **Metrics** stack.
    public func openMetricsQuery(
        metricName: String?,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = MetricsRoute.query(metricName: metricName, timeRange: timeRange)
        selectedTab = .metrics
        apply(route, to: &metricsPath, replacingStack: replacingStack)
    }

    /// Navigates to a trace waterfall detail screen on the **Traces** stack.
    public func openTrace(
        traceID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = TracesRoute.traceDetail(traceID: traceID, timeRange: timeRange)
        selectedTab = .traces
        apply(route, to: &tracesPath, replacingStack: replacingStack)
    }

    /// Pops every route from `tab`'s stack back to its root view.
    public func resetStack(for tab: ObserveTab) {
        switch tab {
        case .now:
            nowPath.removeAll()
        case .issues:
            issuesPath.removeAll()
        case .logs:
            logsPath.removeAll()
        case .metrics:
            metricsPath.removeAll()
        case .traces:
            tracesPath.removeAll()
        }
    }

    /// Clears all five tab stacks so no routes from a previous server or session remain active.
    public func resetAllStacks() {
        nowPath.removeAll()
        issuesPath.removeAll()
        logsPath.removeAll()
        metricsPath.removeAll()
        tracesPath.removeAll()
    }

    private func apply<Route: Equatable>(
        _ route: Route,
        to path: inout [Route],
        replacingStack: Bool
    ) {
        if replacingStack {
            path = [route]
        } else if path.last != route {
            path.append(route)
        }
    }
}
