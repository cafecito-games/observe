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
        metricName: String?,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = DashboardRoute.metricQuery(metricName: metricName, timeRange: timeRange)
        commitTransition(to: .dashboards) {
            apply(route, to: &dashboardsPath, replacingStack: replacingStack)
        }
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

    /// Navigates to a metric query screen on the **Metrics** stack.
    public func openMetricsQuery(
        metricName: String?,
        timeRange: TimeRange,
        replacingStack: Bool = false
    ) {
        let route = MetricsRoute.query(metricName: metricName, timeRange: timeRange)
        commitTransition(to: .metrics) {
            apply(route, to: &metricsPath, replacingStack: replacingStack)
        }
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
        lastTransitionChangedTab = tabWillChange
        mutatePath()
        if let dashboardID, selectedDashboardID != dashboardID {
            selectedDashboardID = dashboardID
        }
        if tabWillChange {
            selectedTab = targetTab
        }
    }

    fileprivate func incrementResetGeneration() {
        resetGeneration &+= 1
    }

    fileprivate func markTabChangeTransition() {
        lastTransitionChangedTab = true
    }

    fileprivate func removeBoardRoutesFromDashboardsPath() {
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

extension AppRouter {
    /// Maps dashboard selection and stack routes cleanly across compact and regular size classes so
    /// neither layout duplicates board routes nor loses active drill-down state.
    public func reconcileDashboardNavigation(
        from previousMode: ObserveShellLayoutMode?,
        to nextMode: ObserveShellLayoutMode
    ) {
        switch nextMode {
        case .regularSplitView:
            let resolvedBoardID = lastBoardID(in: dashboardsPath)
            removeBoardRoutesFromDashboardsPath()
            if let resolvedBoardID, selectedDashboardID != resolvedBoardID {
                selectedDashboardID = resolvedBoardID
            }
        case .compactTabs:
            guard previousMode == .regularSplitView else {
                return
            }
            if case .board = dashboardsPath.first {
                return
            }
            if !dashboardsPath.isEmpty {
                dashboardsPath.insert(.board(selectedDashboardID), at: 0)
            } else {
                dashboardsPath = [.board(selectedDashboardID)]
            }
        }
    }

    /// Ensures ``selectedDashboardID`` and any pushed `.board` routes refer to entries present in a
    /// loaded `catalogStore`, falling back to built-in *On call* if the selected board disappeared.
    public func reconcileSelectedDashboard(against catalogStore: DashboardCatalogStore) {
        guard catalogStore.catalogState.isLoaded else {
            return
        }
        let filteredPath = dashboardsPath.filter { route in
            if case .board(let boardID) = route {
                return catalogStore.entry(for: boardID) != nil
            }
            return true
        }
        if filteredPath != dashboardsPath {
            dashboardsPath = filteredPath
        }
        if catalogStore.entry(for: selectedDashboardID) == nil {
            let fallbackBoardID =
                catalogStore.builtInOnCallEntry?.id
                ?? catalogStore.entries.first?.id
                ?? .builtInOnCall
            if selectedDashboardID != fallbackBoardID {
                selectedDashboardID = fallbackBoardID
            }
        }
    }

    /// Pops every route from `tab`'s stack back to its root view.
    public func resetStack(for tab: ObserveTab) {
        switch tab {
        case .dashboards:
            if !dashboardsPath.isEmpty { dashboardsPath.removeAll() }
        case .issues:
            if !issuesPath.isEmpty { issuesPath.removeAll() }
        case .logs:
            if !logsPath.isEmpty { logsPath.removeAll() }
        case .metrics:
            if !metricsPath.isEmpty { metricsPath.removeAll() }
        case .traces:
            if !tracesPath.isEmpty { tracesPath.removeAll() }
        }
    }

    /// Clears all five tab stacks and resets the active board selection to built-in *On call* so no
    /// routes or board identities from a previous server or session remain active.
    public func resetAllStacks() {
        markTabChangeTransition()
        if !dashboardsPath.isEmpty { dashboardsPath.removeAll() }
        if !issuesPath.isEmpty { issuesPath.removeAll() }
        if !logsPath.isEmpty { logsPath.removeAll() }
        if !metricsPath.isEmpty { metricsPath.removeAll() }
        if !tracesPath.isEmpty { tracesPath.removeAll() }
        if selectedDashboardID != .builtInOnCall {
            selectedDashboardID = .builtInOnCall
        }
        incrementResetGeneration()
    }

    /// Pops the top route from `tab`'s stack (or the currently selected tab when `tab` is `nil`),
    /// returning `true` if a route was popped.
    @discardableResult
    public func popTopRoute(for tab: ObserveTab? = nil) -> Bool {
        clearTabChangeAnimationFlag()
        switch tab ?? selectedTab {
        case .dashboards:
            guard !dashboardsPath.isEmpty else { return false }
            dashboardsPath.removeLast()
            return true
        case .issues:
            guard !issuesPath.isEmpty else { return false }
            issuesPath.removeLast()
            return true
        case .logs:
            guard !logsPath.isEmpty else { return false }
            logsPath.removeLast()
            return true
        case .metrics:
            guard !metricsPath.isEmpty else { return false }
            metricsPath.removeLast()
            return true
        case .traces:
            guard !tracesPath.isEmpty else { return false }
            tracesPath.removeLast()
            return true
        }
    }

    private func lastBoardID(in path: [DashboardRoute]) -> DashboardCatalogID? {
        for route in path.reversed() {
            if case .board(let boardID) = route {
                return boardID
            }
        }
        return nil
    }
}
