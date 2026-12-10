// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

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
