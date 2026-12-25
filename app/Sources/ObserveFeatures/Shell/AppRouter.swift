// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` coordinator owning the active tab, active composite dashboard selection,
/// and all five independent, type-safe navigation stacks so in-app taps, adaptive compact/regular
/// layout transitions, and external deep links use the exact same route values.
@MainActor
@Observable
public final class AppRouter {
    public var selectedTab: ObserveTab {
        didSet {
            if selectedTab != oldValue {
                lastTransitionChangedTab = true
                onTabSelected?(selectedTab)
            }
        }
    }

    /// Active composite dashboard identity shared between the regular sidebar and compact stack.
    /// Defaults to the synthesized built-in *On call* dashboard.
    public var selectedDashboardID: DashboardCatalogID

    public var dashboardsPath: [DashboardRoute] = []
    public var issuesPath: [IssuesRoute] = []
    public var logsPath: [LogsRoute] = []
    public var metricsPath: [MetricsRoute] = []
    public var tracesPath: [TracesRoute] = []

    /// Monotonic counter incremented atomically whenever ``resetAllStacks()`` clears session routes
    /// so any in-flight async deep-link or lifecycle work can detect a reset and avoid repopulating
    /// a cleared stack.
    public private(set) var resetGeneration: UInt64 = 0

    /// `true` when the most recent router mutation changed ``selectedTab`` so the regular-width
    /// detail `NavigationStack` can suppress cross-tab push animations without disabling in-tab
    /// push/pop transitions.
    internal private(set) var lastTransitionChangedTab: Bool = false

    /// Set when a programmatic route push (such as push notification tap or cross-screen drill-in)
    /// updated a non-empty detail path alongside a tab/sidebar selection change so macOS's native
    /// `List(selection:)` cannot implicitly wipe `regularDetailPath` in the same layout cycle.
    @ObservationIgnored
    internal var suppressImplicitEmptyPathReset: Bool = false

    @ObservationIgnored
    private var onTabSelected: ((ObserveTab) -> Void)?

    public init(
        selectedTab: ObserveTab = .dashboards,
        selectedDashboardID: DashboardCatalogID = .builtInOnCall,
        onTabSelected: ((ObserveTab) -> Void)? = nil
    ) {
        self.selectedTab = selectedTab
        self.selectedDashboardID = selectedDashboardID
        self.onTabSelected = onTabSelected
    }

    /// Registers a callback invoked whenever ``selectedTab`` changes.
    internal func setOnTabSelected(_ handler: ((ObserveTab) -> Void)?) {
        onTabSelected = handler
    }

    /// Current regular-width sidebar selection derived from ``selectedTab`` and ``selectedDashboardID``.
    public var sidebarSelection: ObserveSidebarSelection {
        switch selectedTab {
        case .dashboards:
            return .dashboard(selectedDashboardID)
        case .issues,
            .logs,
            .metrics,
            .traces:
            return .explore(selectedTab)
        }
    }

    /// `true` when any of the five tab navigation stacks currently has pushed routes.
    public var hasAnyPushedRoutes: Bool {
        !dashboardsPath.isEmpty
            || !issuesPath.isEmpty
            || !logsPath.isEmpty
            || !metricsPath.isEmpty
            || !tracesPath.isEmpty
    }

    /// Returns the number of pushed routes currently preserved on `tab`'s stack.
    public func stackDepth(for tab: ObserveTab) -> Int {
        switch tab {
        case .dashboards:
            return dashboardsPath.count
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

    /// Applies a regular-width sidebar selection without forking navigation state by size class.
    public func applySidebarSelection(_ selection: ObserveSidebarSelection) {
        switch selection {
        case .dashboard(let boardID):
            selectDashboard(boardID)
        case .explore(let tab):
            commitTransition(to: tab) {}
        }
    }

    /// Selects `boardID` as the active board in regular-width split view.
    ///
    /// Switching to a different board clears pushed routes on the previous board so the newly
    /// chosen board renders immediately; returning to the already-selected board preserves its stack.
    public func selectDashboard(_ boardID: DashboardCatalogID) {
        let boardChanged = selectedDashboardID != boardID
        commitTransition(to: .dashboards, dashboardID: boardID) {
            if boardChanged {
                if !dashboardsPath.isEmpty {
                    dashboardsPath.removeAll()
                }
            } else {
                removeBoardRoutesFromDashboardsPath()
            }
        }
    }

    /// Opens a dashboard by composite `boardID` on the **Dashboards** navigation stack (used by the
    /// compact catalog list and programmatic board routes) with route deduplication.
    public func openDashboard(
        _ boardID: DashboardCatalogID,
        replacingStack: Bool = false
    ) {
        let route = DashboardRoute.board(boardID)
        commitTransition(to: .dashboards, dashboardID: boardID) {
            apply(route, to: &dashboardsPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to an alert rule detail screen on the **Dashboards** stack.
    public func openAlertDetail(
        ruleID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = DashboardRoute.alertDetail(ruleID: ruleID, timeRange: timeRange)
        commitTransition(to: .dashboards) {
            apply(route, to: &dashboardsPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to an origin-preserving metric query screen on the **Dashboards** stack so a
    /// single Back action returns to the originating dashboard rather than the **Metrics** root.
    public func openDashboardMetricQuery(
        _ scope: MetricScope,
        replacingStack: Bool = false
    ) {
        let route = DashboardRoute.metricQuery(scope)
        commitTransition(to: .dashboards) {
            apply(route, to: &dashboardsPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to an origin-preserving metric query screen on the **Dashboards** stack.
    public func openDashboardMetricQuery(
        metricName: String?,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let scope = MetricScope(metricName: metricName, timeRange: timeRange)
        openDashboardMetricQuery(scope, replacingStack: replacingStack)
    }

    /// Navigates to an issue group detail screen on the **Issues** stack.
    public func openIssueDetail(
        groupID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = IssuesRoute.issueDetail(groupID: groupID, timeRange: timeRange)
        commitTransition(to: .issues) {
            apply(route, to: &issuesPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to a scoped log query view on the **Logs** stack.
    public func openScopedLogs(
        _ scope: LogScope,
        replacingStack: Bool = false
    ) {
        let route = LogsRoute.scoped(scope)
        commitTransition(to: .logs) {
            apply(route, to: &logsPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to a scoped metric query screen on the **Metrics** stack.
    public func openMetricsQuery(
        _ scope: MetricScope,
        replacingStack: Bool = false
    ) {
        let route = MetricsRoute.query(scope)
        commitTransition(to: .metrics) {
            apply(route, to: &metricsPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to a metric query screen on the **Metrics** stack.
    public func openMetricsQuery(
        metricName: String?,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        openMetricsQuery(
            MetricScope(metricName: metricName, timeRange: timeRange),
            replacingStack: replacingStack
        )
    }

    /// Navigates to a trace waterfall detail screen on the **Traces** stack.
    public func openTrace(
        traceID: String,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = TracesRoute.traceDetail(traceID: traceID, timeRange: timeRange)
        commitTransition(to: .traces) {
            apply(route, to: &tracesPath, replacingStack: replacingStack)
        }
    }

    /// Navigates to a project- and time-scoped trace waterfall detail screen on the **Traces** stack.
    public func openScopedTrace(
        _ scope: TraceScope,
        replacingStack: Bool = false
    ) {
        let route = TracesRoute.scopedTraceDetail(scope)
        commitTransition(to: .traces) {
            apply(route, to: &tracesPath, replacingStack: replacingStack)
        }
    }

    /// Clears the cross-tab animation suppression flag for in-tab SwiftUI path updates.
    internal func clearTabChangeAnimationFlag() {
        lastTransitionChangedTab = false
    }

    /// Commits a route transition atomically in SwiftUI-safe order: prepares the destination stack
    /// and optional dashboard identity before exposing `targetTab` so neither `TabView` nor
    /// `NavigationSplitView` observes a tab switch followed by a secondary bound-path mutation.
    internal func commitTransition(
        to targetTab: ObserveTab,
        dashboardID: DashboardCatalogID? = nil,
        mutatePath: () -> Void
    ) {
        let tabWillChange = selectedTab != targetTab
        let boardWillChange = dashboardID != nil && selectedDashboardID != dashboardID
        let selectionWillChange = tabWillChange || boardWillChange
        lastTransitionChangedTab = tabWillChange
        mutatePath()
        if let dashboardID, selectedDashboardID != dashboardID {
            selectedDashboardID = dashboardID
        }
        if tabWillChange {
            selectedTab = targetTab
        }
        if selectionWillChange && !regularDetailPath.isEmpty {
            suppressImplicitEmptyPathReset = true
            Task { @MainActor [weak self] in
                await Task.yield()
                self?.suppressImplicitEmptyPathReset = false
            }
        }
    }

    internal func incrementResetGeneration() {
        resetGeneration &+= 1
    }

    internal func markTabChangeTransition() {
        lastTransitionChangedTab = true
    }

    internal func removeBoardRoutesFromDashboardsPath() {
        let stripped = dashboardsPath.filter { route in
            if case .board = route {
                return false
            }
            return true
        }
        if stripped != dashboardsPath {
            dashboardsPath = stripped
        }
    }

    private func apply<Route: Equatable>(
        _ route: Route,
        to path: inout [Route],
        replacingStack: Bool
    ) {
        if replacingStack {
            let replacement = [route]
            if path != replacement {
                path = replacement
            }
        } else if path.last != route {
            path.append(route)
        }
    }
}
