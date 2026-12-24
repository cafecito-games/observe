// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("Dashboard Shell — Routing, Migration & Adaptive Layout")
struct DashboardShellNavigationTests {
    @Test("Preference store migrates legacy 'now' idempotently and falls back to Dashboards on invalid values")
    @MainActor
    func preferenceStoreMigratesLegacyNowAndHandlesInvalidValues() {
        let suiteName = "games.cafecito.platform.observe.migration.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let preferences = ObserveShellPreferencesStore(userDefaults: defaults)
        #expect(ObserveShellPreferencesStore.defaultTab == .dashboards)
        #expect(preferences.loadLastSelectedTab() == .dashboards)

        // Legacy persisted "now" migrates to .dashboards and persists canonical raw value.
        defaults.set("now", forKey: ObserveShellPreferencesKeys.lastSelectedTab)
        #expect(preferences.loadLastSelectedTab() == .dashboards)
        #expect(defaults.string(forKey: ObserveShellPreferencesKeys.lastSelectedTab) == "dashboards")

        // Replaying loadLastSelectedTab after migration is idempotent.
        #expect(preferences.loadLastSelectedTab() == .dashboards)
        #expect(defaults.string(forKey: ObserveShellPreferencesKeys.lastSelectedTab) == "dashboards")

        // Invalid persisted raw values fall back to .dashboards without stranding the user.
        defaults.set("obsolete-tab", forKey: ObserveShellPreferencesKeys.lastSelectedTab)
        #expect(preferences.loadLastSelectedTab() == .dashboards)

        // All five canonical tabs round-trip cleanly.
        for tab in ObserveTab.allCases {
            preferences.saveLastSelectedTab(tab)
            #expect(preferences.loadLastSelectedTab() == tab)
        }
    }

    @Test("Regular sidebar selection switches boards, preserves Explore stacks, and keeps active board drill-down")
    @MainActor
    func regularSidebarSelectionBehavior() {
        let router = AppRouter()
        let checkoutID = DashboardCatalogID(source: .published, stableID: "checkout-health")
        let infraID = DashboardCatalogID(source: .local, stableID: "local-infra")

        #expect(router.sidebarSelection == .dashboard(.builtInOnCall))

        // Select a published board from the regular sidebar.
        router.applySidebarSelection(.dashboard(checkoutID))
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == checkoutID)
        #expect(router.sidebarSelection == .dashboard(checkoutID))
        #expect(router.dashboardsPath.isEmpty)

        // Push Alert Detail on top of Checkout health, then switch to Explore > Issues and back.
        router.openAlertDetail(ruleID: "checkout/latency-p99", timeRange: .last1Hour)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency-p99", timeRange: .last1Hour)])

        router.applySidebarSelection(.explore(.issues))
        #expect(router.selectedTab == .issues)
        #expect(router.sidebarSelection == .explore(.issues))
        router.openIssueDetail(groupID: "grp-55", timeRange: .last6Hours)

        // Returning to the same board preserves its alert detail stack and keeps Issues stack intact.
        router.applySidebarSelection(.dashboard(checkoutID))
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == checkoutID)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency-p99", timeRange: .last1Hour)])
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-55", timeRange: .last6Hours)])

        // Switching to a different board clears the previous board's detail stack.
        router.applySidebarSelection(.dashboard(infraID))
        #expect(router.selectedTab == .dashboards)
        #expect(router.selectedDashboardID == infraID)
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-55", timeRange: .last6Hours)])
    }

    @Test("Compact and regular transitions map board selection cleanly without duplicating or losing routes")
    @MainActor
    func compactAndRegularLayoutTransitionsDoNotDuplicateRoutes() {
        let router = AppRouter()
        let checkoutID = DashboardCatalogID(source: .published, stableID: "checkout-health")

        // Start in compact mode: tap Checkout health, then tap an alert widget.
        router.reconcileDashboardNavigation(from: nil, to: .compactTabs)
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.selectedDashboardID == .builtInOnCall)

        router.openDashboard(checkoutID)
        // Repeated selection of the same board deduplicates to one route transition.
        router.openDashboard(checkoutID)
        #expect(router.dashboardsPath == [.board(checkoutID)])

        router.openAlertDetail(ruleID: "checkout/error-rate", timeRange: .last15Minutes)
        #expect(
            router.dashboardsPath == [
                .board(checkoutID),
                .alertDetail(ruleID: "checkout/error-rate", timeRange: .last15Minutes),
            ]
        )

        // Compact -> Regular strips redundant .board route while keeping Alert Detail and board selection.
        router.reconcileDashboardNavigation(from: .compactTabs, to: .regularSplitView)
        #expect(router.selectedDashboardID == checkoutID)
        #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/error-rate", timeRange: .last15Minutes)])

        // Regular -> Compact re-inserts .board underneath Alert Detail so Back returns to the board.
        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        #expect(
            router.dashboardsPath == [
                .board(checkoutID),
                .alertDetail(ruleID: "checkout/error-rate", timeRange: .last15Minutes),
            ]
        )

        // Reconciling again in compact is idempotent (no duplicate .board).
        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        #expect(router.dashboardsPath.count == 2)

        // Pop Alert Detail in compact, widen to regular, narrow back to compact -> board stays visible.
        router.dashboardsPath.removeLast()
        #expect(router.dashboardsPath == [.board(checkoutID)])
        router.reconcileDashboardNavigation(from: .compactTabs, to: .regularSplitView)
        #expect(router.dashboardsPath.isEmpty)
        #expect(router.selectedDashboardID == checkoutID)

        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        #expect(router.dashboardsPath == [.board(checkoutID)])

        // Rotating compact -> regular -> compact while on an Explore tab preserves the board route.
        router.selectedTab = .issues
        router.reconcileDashboardNavigation(from: .compactTabs, to: .regularSplitView)
        #expect(router.selectedTab == .issues)
        #expect(router.selectedDashboardID == checkoutID)
        #expect(router.dashboardsPath.isEmpty)

        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        #expect(router.selectedTab == .issues)
        #expect(router.selectedDashboardID == checkoutID)
        #expect(router.dashboardsPath == [.board(checkoutID)])
    }

    @Test("DashboardNavigationActions routes widget taps across stacks and Back returns to same board state")
    @MainActor
    func widgetNavigationActionsPreserveBoardAndControlState() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())
        let router = context.router
        let actions = DashboardNavigationActions(router: router)

        // Open On call in compact stack and customize its viewer controls.
        router.openDashboard(.builtInOnCall)
        let boardStore = context.dashboardSession.boardStore(for: .builtInOnCall)
        boardStore.setRangeOverride(.last6Hours)
        boardStore.setSectionExpanded(false, for: "overview")

        // Tap alert widget -> pushes Alert Detail on Dashboards stack.
        actions.openAlertDetail?("payments/high-errors", .last6Hours)
        #expect(router.selectedTab == .dashboards)
        #expect(
            router.dashboardsPath == [
                .board(.builtInOnCall),
                .alertDetail(ruleID: "payments/high-errors", timeRange: .last6Hours),
            ]
        )

        // Back pops Alert Detail and returns to the same board store with preserved control state.
        router.dashboardsPath.removeLast()
        #expect(router.dashboardsPath == [.board(.builtInOnCall)])
        let returnedStore = context.dashboardSession.boardStore(for: .builtInOnCall)
        #expect(returnedStore === boardStore)
        #expect(returnedStore.viewerState.rangeOverride == .last6Hours)
        #expect(returnedStore.viewerState.sectionExpansionOverrides["overview"] == false)

        // Tap issue, log, and trace widgets -> route to respective stacks while preserving board store.
        actions.openIssueDetail?("grp-42", .last6Hours)
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-42", timeRange: .last6Hours)])

        let scope = LogScope(timeRange: .last6Hours, levels: [.error], service: "checkout-api")
        actions.openScopedLogs?(scope)
        #expect(router.selectedTab == .logs)
        #expect(router.logsPath == [.scoped(scope)])

        actions.openTrace?("trace-99", .last6Hours)
        #expect(router.selectedTab == .traces)
        #expect(router.tracesPath == [.traceDetail(traceID: "trace-99", timeRange: .last6Hours)])

        // Switching back to Dashboards returns to the exact same board and viewer state.
        router.selectedTab = .dashboards
        #expect(router.dashboardsPath == [.board(.builtInOnCall)])
        #expect(context.dashboardSession.boardStore(for: .builtInOnCall) === boardStore)
        #expect(boardStore.viewerState.rangeOverride == .last6Hours)
    }

    @Test("Disappearing selected board reconciles back to built-in On call once catalog loads")
    @MainActor
    func disappearingSelectedBoardFallsBackToOnCall() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let shellStore = harness.makeShellStore()
        let session = try #require(shellStore.dashboardSession)
        let missingBoard = DashboardCatalogID(source: .published, stableID: "deleted-board")

        shellStore.router.openDashboard(missingBoard)
        // Before catalog loads, selection is preserved so in-flight hydration isn't clobbered.
        shellStore.router.reconcileSelectedDashboard(against: session.catalogStore)
        #expect(shellStore.router.selectedDashboardID == missingBoard)
        #expect(shellStore.router.dashboardsPath == [.board(missingBoard)])

        // Once catalog loads without that board, selection falls back to On call and removes stale route.
        await session.loadCatalogIfNeeded()
        shellStore.router.reconcileSelectedDashboard(against: session.catalogStore)
        #expect(shellStore.router.selectedDashboardID == .builtInOnCall)
        #expect(shellStore.router.dashboardsPath.isEmpty)
    }

    @Test("Screen registry injects rendererRegistry and onEnterGlance hook and constructs dashboard shell views")
    @MainActor
    func screenRegistryInjectsRendererAndGlanceHooks() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        var customRenderers = DashboardWidgetRendererRegistry.empty
        customRenderers.register(.note) { _ in
            Text("Custom note renderer")
        }

        var glanceTriggeredBoardID: DashboardCatalogID?
        let registry = ObserveShellScreenRegistry(
            dashboardRendererRegistry: customRenderers,
            onEnterGlance: { store, _ in
                glanceTriggeredBoardID = store.boardID
            }
        )

        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())
        #expect(registry.dashboardRendererRegistry.hasRenderer(for: .note))
        #expect(registry.onEnterGlance != nil)

        let boardStore = context.dashboardSession.boardStore(for: .builtInOnCall)
        registry.onEnterGlance?(boardStore, context)
        #expect(glanceTriggeredBoardID == .builtInOnCall)

        // Construct all shell views on MainActor cleanly.
        let catalogView = DashboardCatalogListView(context: context)
        let hostView = DashboardBoardHostView(
            boardID: .builtInOnCall,
            context: context,
            rendererRegistry: customRenderers,
            onEnterGlance: { store in
                glanceTriggeredBoardID = store.boardID
            }
        )
        let sidebarView = DashboardSidebarView(
            context: context,
            selection: .constant(.dashboard(.builtInOnCall))
        )
        _ = catalogView.body
        _ = hostView.body
        _ = sidebarView.body
        _ = registry.makeDashboardsCatalogRoot(context)
        _ = registry.makeDashboardViewer(.builtInOnCall, context)
    }
}

extension DashboardShellNavigationTests {
    @Test("Regular and compact metric drill-down returns to originating board and preserves viewer state")
    @MainActor
    func metricWidgetDrilldownReturnsToOriginatingBoardAndPreservesState() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }
        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())
        let router = context.router
        let actions = DashboardNavigationActions(router: router)
        let checkoutID = DashboardCatalogID(source: .published, stableID: "checkout-health")

        router.reconcileDashboardNavigation(from: nil, to: .regularSplitView)
        router.applySidebarSelection(.dashboard(checkoutID))
        let boardStore = context.dashboardSession.boardStore(for: checkoutID)
        boardStore.setRangeOverride(.last6Hours)
        boardStore.setSelectedVariable("staging", for: "env")
        boardStore.setSectionExpanded(false, for: "deep-dive")

        let latencyScope = MetricScope(
            metricName: "api.latency_ms",
            timeRange: .last6Hours,
            aggregations: [.p99],
            whereFilters: ["env": "staging"]
        )

        // Regular drill-down with repeated tap deduplication.
        actions.openMetricsQuery?(latencyScope)
        actions.openMetricsQuery?(latencyScope)
        #expect(router.selectedTab == .dashboards && router.selectedDashboardID == checkoutID)
        #expect(router.dashboardsPath == [.metricQuery(latencyScope)])
        #expect(router.metricsPath.isEmpty)

        // Regular -> Compact preserves board below metric query, and one Back returns to that board.
        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        router.reconcileDashboardNavigation(from: .regularSplitView, to: .compactTabs)
        #expect(
            router.dashboardsPath == [
                .board(checkoutID),
                .metricQuery(latencyScope),
            ]
        )
        router.dashboardsPath.removeLast()
        #expect(router.dashboardsPath == [.board(checkoutID)] && router.selectedDashboardID == checkoutID)

        // Compact drill-down -> Regular -> Back returns to checkout board with intact store state.
        actions.openMetricsQuery?(latencyScope)
        actions.openMetricsQuery?(latencyScope)
        router.reconcileDashboardNavigation(from: .compactTabs, to: .regularSplitView)
        #expect(router.dashboardsPath == [.metricQuery(latencyScope)])
        router.dashboardsPath.removeLast()
        #expect(router.dashboardsPath.isEmpty && router.selectedDashboardID == checkoutID)
        #expect(context.dashboardSession.boardStore(for: checkoutID) === boardStore)
        #expect(boardStore.viewerState.rangeOverride == .last6Hours)
        #expect(boardStore.viewerState.selectedVariables["env"] == "staging")
        #expect(boardStore.viewerState.sectionExpansionOverrides["deep-dive"] == false)
    }

    @Test("Sidebar board switch, Metrics-tab query Back, and session reset keep origin routes isolated")
    @MainActor
    func metricDrilldownBoardSwitchMetricsTabAndResetBehavior() throws {
        let router = AppRouter()
        let actions = DashboardNavigationActions(router: router)
        let checkoutID = DashboardCatalogID(source: .published, stableID: "checkout-health")
        let infraID = DashboardCatalogID(source: .local, stableID: "local-infra")

        let latencyScope = MetricScope(metricName: "api.latency_ms", timeRange: .last6Hours)
        router.applySidebarSelection(.dashboard(checkoutID))
        actions.openMetricsQuery?(latencyScope)
        router.applySidebarSelection(.dashboard(infraID))
        #expect(router.selectedDashboardID == infraID && router.dashboardsPath.isEmpty)

        // Direct Metrics-tab navigation continues to use metricsPath and return to Metrics root on Back.
        router.openMetricsQuery(metricName: "api.latency_ms", timeRange: .last6Hours)
        #expect(router.selectedTab == .metrics)
        #expect(router.metricsPath == [.query(latencyScope)])
        #expect(router.dashboardsPath.isEmpty)
        router.metricsPath.removeLast()
        #expect(router.selectedTab == .metrics && router.metricsPath.isEmpty)

        // Server reset clears both dashboard-origin and standalone metrics routes.
        actions.openMetricsQuery?(latencyScope)
        router.openMetricsQuery(metricName: "cpu.load", timeRange: .last1Hour)
        router.resetAllStacks()
        #expect(router.dashboardsPath.isEmpty && router.metricsPath.isEmpty)
        #expect(router.selectedDashboardID == .builtInOnCall)
    }
}
