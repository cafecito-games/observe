// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

extension ObserveAdaptiveShellContentView {
    internal func regularDetailDestination(for route: ObserveRegularDetailRoute) -> AnyView {
        switch route {
        case .dashboard(let dashboardRoute):
            return dashboardsDestination(for: dashboardRoute)
        case .issue(let issuesRoute):
            return issuesDestination(for: issuesRoute)
        case .log(let logsRoute):
            return logsDestination(for: logsRoute)
        case .metric(let metricsRoute):
            return metricsDestination(for: metricsRoute)
        case .trace(let tracesRoute):
            return tracesDestination(for: tracesRoute)
        }
    }

    @ViewBuilder
    internal func tabStack(for tab: ObserveTab) -> some View {
        switch tab {
        case .dashboards:
            makeStack(
                path: $router.dashboardsPath,
                root: screenRegistry.makeDashboardsCatalogRoot(context)
            ) { route in
                dashboardsDestination(for: route)
            }
        case .issues:
            makeStack(path: $router.issuesPath, root: screenRegistry.makeIssuesRoot(context)) { route in
                issuesDestination(for: route)
            }
        case .logs:
            makeStack(path: $router.logsPath, root: screenRegistry.makeLogsRoot(context)) { route in
                logsDestination(for: route)
            }
        case .metrics:
            makeStack(path: $router.metricsPath, root: screenRegistry.makeMetricsRoot(context)) { route in
                metricsDestination(for: route)
            }
        case .traces:
            makeStack(path: $router.tracesPath, root: screenRegistry.makeTracesRoot(context)) { route in
                tracesDestination(for: route)
            }
        }
    }

    private func makeStack<Route: Hashable>(
        path: Binding<[Route]>,
        root: AnyView,
        destination: @escaping (Route) -> AnyView
    ) -> some View {
        NavigationStack(path: path) {
            root
                .toolbar {
                    serverSwitcherToolbarItem
                }
                .navigationDestination(for: Route.self, destination: destination)
        }
    }

    @ToolbarContentBuilder
    internal var serverSwitcherToolbarItem: some ToolbarContent {
        #if os(macOS)
            if context.shellStore.enrolledProfiles.count >= 2 {
                ToolbarSpacer(.fixed)
                ToolbarItem(placement: .primaryAction) {
                    macServerSwitcherMenu
                }
            }
        #else
            ToolbarItem(placement: .primaryAction) {
                ObserveServerSwitcherView(shellStore: context.shellStore)
            }
        #endif
    }
}
