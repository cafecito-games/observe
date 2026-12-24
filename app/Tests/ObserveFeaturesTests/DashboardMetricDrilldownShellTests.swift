// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: UIKit navigation-bar back button drill-down tests target iOS/iPadOS.

    import Foundation
    import ObserveFeatures
    import ObserveKit
    import ObserveTestKit
    import SwiftUI
    import Testing
    import UIKit

    @Suite("Dashboard Metric Drill-Down — Hosted Shell Navigation", .serialized)
    @MainActor
    struct DashboardMetricDrilldownShellTests {
        private typealias Support = DashboardMetricDrilldownShellTestSupport

        @Test("Regular-width iPad dashboard metric widget tap pushes query and Back returns to same board and store")
        func regularWidthMetricWidgetTapAndBackPreservesBoardAndStore() async throws {
            try await verifyHostedMetricDrilldown(layout: .regular)
        }

        @Test(
            "Compact-width dashboard metric widget tap pushes query after board and Back returns to originating board")
        func compactWidthMetricWidgetTapAndBackReturnsToOriginatingBoard() async throws {
            try await verifyHostedMetricDrilldown(layout: .compact)
        }

        @Test("Metrics-tab query still pops back to Metrics root without touching Dashboards state")
        func metricsTabQueryBackReturnsToMetricsRoot() async throws {
            let harness = try Support.makeEnrolledHarness()
            defer { harness.cleanup() }
            let shellStore = harness.makeShellStore()
            defer { shellStore.dashboardSession?.dispose() }
            let context = try #require(shellStore.makeShellContext())
            let captured = CapturedMetricQueryNavigation()
            let registry = ObserveShellScreenRegistry(
                makeMetricsRoot: { _ in AnyView(Text("Metrics Root Fixture").navigationTitle("Metrics")) },
                makeMetricsQuery: Support.makeMetricsQueryHandler(captured: captured)
            )

            let checkoutID = DashboardCatalogID(source: .published, stableID: "checkout-health")
            context.router.openDashboard(checkoutID)
            context.router.selectedTab = .metrics

            let hosted = Support.makeHostedShell(shellStore: shellStore, registry: registry, layout: .compact)
            defer { Support.teardownHostedShell(hosted) }
            await Support.pump(hosted)

            context.router.openMetricsQuery(metricName: "api.latency_ms", timeRange: .last6Hours)
            let metricsNav = try await Support.waitForActiveNavigationController(in: hosted, minimumDepth: 2)
            let expectedMetricsScope = MetricScope(metricName: "api.latency_ms", timeRange: .last6Hours)
            #expect(context.router.selectedTab == .metrics)
            #expect(context.router.metricsPath == [.query(expectedMetricsScope)])
            #expect(context.router.dashboardsPath == [.board(checkoutID)])
            #expect(Set(captured.scopes) == [expectedMetricsScope])
            #expect(metricsNav.navigationBar.backItem != nil)

            Support.driveVisibleBackAction(on: metricsNav)
            try await Support.waitUntil(hosted) {
                context.router.metricsPath.isEmpty && metricsNav.viewControllers.count == 1
            }

            #expect(context.router.selectedTab == .metrics && context.router.metricsPath.isEmpty)
            #expect(context.router.dashboardsPath == [.board(checkoutID)])
            #expect(context.router.selectedDashboardID == checkoutID)
        }

        private func verifyHostedMetricDrilldown(layout: HostedShellLayout) async throws {
            var fakeMetricsService: FakeMetricService?
            let harness = try Support.makeCheckoutBoardHarness { metricsService in
                MainActor.assumeIsolated {
                    fakeMetricsService = metricsService
                }
            }
            defer { harness.cleanup() }
            let shellStore = harness.makeShellStore()
            defer { shellStore.dashboardSession?.dispose() }
            let context = try #require(shellStore.makeShellContext())
            let captured = CapturedMetricQueryNavigation()
            let screenRegistry = try Support.makeInstrumentedScreenRegistry(captured: captured)
            let hosted = Support.makeHostedShell(shellStore: shellStore, registry: screenRegistry, layout: layout)
            defer { Support.teardownHostedShell(hosted) }

            let boardID = DashboardCatalogID(source: .published, stableID: "checkout-health")
            let initialStore = try await loadAndCustomizeBoard(boardID: boardID, in: context, layout: layout)
            let statPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
            try await Support.waitUntil(hosted) {
                captured.widgetTap != nil && initialStore.widgetState(at: statPosition)?.executionState?.value != nil
            }

            let tapAction = try #require(captured.widgetTap)
            tapAction()
            tapAction()

            let navController = try await Support.waitForActiveNavigationController(
                in: hosted,
                minimumDepth: layout == .regular ? 2 : 3
            )
            assertPushedMetricState(router: context.router, boardID: boardID, layout: layout, captured: captured)
            #expect(navController.navigationBar.backItem != nil)

            try await assertExecutedExplorerQuery(metricsService: try #require(fakeMetricsService), in: hosted)

            Support.driveVisibleBackAction(on: navController)
            let expectedDepthAfterBack = layout == .regular ? 1 : 2
            try await Support.waitUntil(hosted) {
                navController.viewControllers.count == expectedDepthAfterBack
                    && context.router.dashboardsPath.count == (layout == .regular ? 0 : 1)
            }
            assertReturnedBoardState(
                context: context,
                boardID: boardID,
                layout: layout,
                initialStore: initialStore,
                statPosition: statPosition
            )
        }

        private func assertExecutedExplorerQuery(
            metricsService: FakeMetricService,
            in hosted: HostedShellContainer
        ) async throws {
            try await Support.waitUntil(hosted) {
                metricsService.recordedMetricQueries.contains { $0.timeRange == .last6Hours }
            }
            let explorerQuery = try #require(
                metricsService.recordedMetricQueries.last { $0.timeRange == .last6Hours }
            )
            #expect(explorerQuery.name == "api.latency_ms")
            #expect(explorerQuery.aggregations == [.p99])
            #expect(explorerQuery.whereFilters == ["env": "staging", "service": "checkout-api"])
            #expect(explorerQuery.groupBy == ["route"])
            #expect(explorerQuery.top == 5)
            #expect(explorerQuery.step == nil)
        }

        private func loadAndCustomizeBoard(
            boardID: DashboardCatalogID,
            in context: ObserveShellContext,
            layout: HostedShellLayout
        ) async throws -> DashboardStore {
            await context.dashboardSession.loadCatalogIfNeeded()
            if layout == .regular {
                context.router.applySidebarSelection(.dashboard(boardID))
            } else {
                context.router.openDashboard(boardID)
            }
            let store = context.dashboardSession.boardStore(for: boardID)
            store.onAppear()
            store.setRangeOverride(.last6Hours)
            store.setSelectedVariable("staging", for: "env")
            store.setSectionExpanded(false, for: "deep-dive")
            store.syncFromCatalog(triggerExecutionIfChanged: true)
            await store.waitForActiveRefresh()
            return store
        }

        private func assertPushedMetricState(
            router: AppRouter,
            boardID: DashboardCatalogID,
            layout: HostedShellLayout,
            captured: CapturedMetricQueryNavigation
        ) {
            #expect(router.selectedTab == .dashboards && router.selectedDashboardID == boardID)
            #expect(router.metricsPath.isEmpty)
            let expectedScope = MetricScope(
                metricName: "api.latency_ms",
                timeRange: .last6Hours,
                aggregations: [.p99],
                groupBy: ["route"],
                whereFilters: ["env": "staging", "service": "checkout-api"],
                topK: 5
            )
            let expectedPath: [DashboardRoute] =
                layout == .regular
                ? [.metricQuery(expectedScope)]
                : [.board(boardID), .metricQuery(expectedScope)]
            #expect(router.dashboardsPath == expectedPath)
            #expect(Set(captured.scopes) == [expectedScope])
        }

        private func assertReturnedBoardState(
            context: ObserveShellContext,
            boardID: DashboardCatalogID,
            layout: HostedShellLayout,
            initialStore: DashboardStore,
            statPosition: DashboardWidgetPosition
        ) {
            #expect(context.router.selectedTab == .dashboards && context.router.selectedDashboardID == boardID)
            #expect(context.router.metricsPath.isEmpty)
            #expect(context.router.dashboardsPath == (layout == .regular ? [] : [.board(boardID)]))

            let returnedStore = context.dashboardSession.boardStore(for: boardID)
            #expect(returnedStore === initialStore)
            #expect(returnedStore.viewerState.rangeOverride == .last6Hours)
            #expect(returnedStore.viewerState.selectedVariables["env"] == "staging")
            #expect(returnedStore.viewerState.sectionExpansionOverrides["deep-dive"] == false)
            #expect(returnedStore.widgetState(at: statPosition)?.executionState?.value != nil)
        }
    }
#endif
