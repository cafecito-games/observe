// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

/// Unified route wrapper backing the single stable `NavigationStack` inside the regular-width
/// `NavigationSplitView` detail column.
///
/// Wrapping all five per-tab typed routes into one stable `Hashable` enum guarantees that
/// `NavigationSplitView`'s single detail `NavigationColumnState` never observes two different
/// `AnyNavigationPath` element types (which otherwise raises
/// `SwiftUI.AnyNavigationPath.Error.comparisonTypeMismatch` inside
/// `NavigationColumnState.boundPathChange(to:environment:)`).
internal enum ObserveRegularDetailRoute: Hashable, Sendable {
    case dashboard(DashboardRoute)
    case issue(IssuesRoute)
    case log(LogsRoute)
    case metric(MetricsRoute)
    case trace(TracesRoute)

    /// Top-level tab that owns this route value.
    internal var ownerTab: ObserveTab {
        switch self {
        case .dashboard:
            return .dashboards
        case .issue:
            return .issues
        case .log:
            return .logs
        case .metric:
            return .metrics
        case .trace:
            return .traces
        }
    }
}

extension AppRouter {
    /// Projects the active tab's typed path into the unified regular split-view detail route array.
    internal var regularDetailPath: [ObserveRegularDetailRoute] {
        switch selectedTab {
        case .dashboards:
            return dashboardsPath.map(ObserveRegularDetailRoute.dashboard)
        case .issues:
            return issuesPath.map(ObserveRegularDetailRoute.issue)
        case .logs:
            return logsPath.map(ObserveRegularDetailRoute.log)
        case .metrics:
            return metricsPath.map(ObserveRegularDetailRoute.metric)
        case .traces:
            return tracesPath.map(ObserveRegularDetailRoute.trace)
        }
    }

    /// Applies a SwiftUI-driven path update (such as Back navigation) from the regular-width
    /// `NavigationSplitView` detail stack back to the active tab's typed stack.
    ///
    /// Any update containing a route belonging to a different tab is rejected so a stale callback
    /// during a tab transition can never corrupt another tab's typed path.
    internal func applyRegularDetailPath(_ newPath: [ObserveRegularDetailRoute]) {
        let activeTab = selectedTab
        guard newPath.allSatisfy({ $0.ownerTab == activeTab }) else {
            return
        }
        clearTabChangeAnimationFlag()
        switch activeTab {
        case .dashboards:
            replacePathIfChanged(&dashboardsPath, with: newPath.compactMap(Self.extractDashboardRoute))
        case .issues:
            replacePathIfChanged(&issuesPath, with: newPath.compactMap(Self.extractIssuesRoute))
        case .logs:
            replacePathIfChanged(&logsPath, with: newPath.compactMap(Self.extractLogsRoute))
        case .metrics:
            replacePathIfChanged(&metricsPath, with: newPath.compactMap(Self.extractMetricsRoute))
        case .traces:
            replacePathIfChanged(&tracesPath, with: newPath.compactMap(Self.extractTracesRoute))
        }
    }

    private func replacePathIfChanged<Route: Equatable>(_ path: inout [Route], with next: [Route]) {
        if path != next {
            path = next
        }
    }

    private static func extractDashboardRoute(_ route: ObserveRegularDetailRoute) -> DashboardRoute? {
        guard case .dashboard(let value) = route else { return nil }
        return value
    }

    private static func extractIssuesRoute(_ route: ObserveRegularDetailRoute) -> IssuesRoute? {
        guard case .issue(let value) = route else { return nil }
        return value
    }

    private static func extractLogsRoute(_ route: ObserveRegularDetailRoute) -> LogsRoute? {
        guard case .log(let value) = route else { return nil }
        return value
    }

    private static func extractMetricsRoute(_ route: ObserveRegularDetailRoute) -> MetricsRoute? {
        guard case .metric(let value) = route else { return nil }
        return value
    }

    private static func extractTracesRoute(_ route: ObserveRegularDetailRoute) -> TracesRoute? {
        guard case .trace(let value) = route else { return nil }
        return value
    }
}

/// Stable root view container inside the regular-width `NavigationSplitView` detail `NavigationStack`
/// so `.toolbar` and `.navigationDestination(for: ObserveRegularDetailRoute.self)` remain attached
/// to one persistent view identity across tab switches.
@MainActor
internal struct ObserveRegularDetailRootView: View {
    let selectedTab: ObserveTab
    let selectedDashboardID: DashboardCatalogID
    let context: ObserveShellContext
    let screenRegistry: ObserveShellScreenRegistry

    var body: some View {
        switch selectedTab {
        case .dashboards:
            screenRegistry.makeDashboardViewer(selectedDashboardID, context)
                .id(selectedDashboardID)
        case .issues:
            screenRegistry.makeIssuesRoot(context)
        case .logs:
            screenRegistry.makeLogsRoot(context)
        case .metrics:
            screenRegistry.makeMetricsRoot(context)
        case .traces:
            screenRegistry.makeTracesRoot(context)
        }
    }
}
