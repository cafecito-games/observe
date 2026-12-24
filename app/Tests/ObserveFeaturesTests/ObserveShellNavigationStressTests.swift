// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: UIKit NavigationSplitView/TabView stress harness targets iOS/iPadOS.

    import Foundation
    import ObserveKit
    import ObserveTestKit
    import SwiftUI
    import Testing

    @testable import ObserveFeatures

    /// Hosted SwiftUI navigation regression and stress tests for issue #328.
    ///
    /// Incident reference (for crash signature matching):
    /// - Incident ID: `EDC9C8C6-103E-4F2C-89AE-CDF16781A1F7`
    /// - App: `ObserveApp` 0.9.0 (build 7), TestFlight, bundle `games.cafecito.platform.observe`
    /// - Device: iPad Pro 13-inch (M5), model `iPad17,3`
    /// - OS: iPadOS 26.5.2 (23F84)
    /// - Exception: `EXC_BREAKPOINT (SIGTRAP)`, termination code 5 on main thread
    /// - Crash signature:
    ///   `_assertionFailure` -> `swift_unexpectedError`
    ///   -> `SwiftUI.NavigationColumnState.boundPathChange(to:environment:)`
    ///   -> `SwiftUI.NavigationColumnState.update(for:shouldAnimate:splitViewState:)`
    ///   -> `SwiftUI.NavigationState.update(for:controllerCache:)`
    ///   -> `SwiftUI.NavigationAuthority.flushRequestQueue()`
    @MainActor
    @Suite("Observe Shell Navigation — Hosted Stability & Stress (#328)", .serialized)
    struct ObserveShellNavigationStressTests {
        @Test("Regular-width iPad NavigationSplitView survives 120 rapid cross-tab, Back, refresh, and reset cycles")
        func regularSplitView120CycleStress() async throws {
            let harness = try ShellTestHarness()
            defer { harness.cleanup() }

            ObserveShellNavigationTestWindow.configurePublishedCheckoutCatalog(in: harness)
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
            let boardStore = context.dashboardSession.boardStore(for: .builtInOnCall)

            let host = ObserveShellNavigationTestWindow(
                shellStore: shellStore,
                screenRegistry: ObserveShellNavigationTestWindow.makeLightweightRegistry(),
                horizontalSizeClass: .regular,
                frame: ObserveShellNavigationTestWindow.regularFrame
            )
            await host.flushSwiftUI()

            for cycle in 0..<120 {
                await runRegularStressCycle(
                    cycle: cycle,
                    context: context,
                    actions: actions,
                    boardStore: boardStore,
                    host: host
                )
            }
            await host.teardown()
        }

        @Test("Compact TabView and compact <-> regular transitions survive 100 rapid cycles with pushed routes")
        func compactTabViewAndSizeClassTransition100CycleStress() async throws {
            let harness = try ShellTestHarness()
            defer { harness.cleanup() }

            ObserveShellNavigationTestWindow.configurePublishedCheckoutCatalog(in: harness)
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

            let host = ObserveShellNavigationTestWindow(
                shellStore: shellStore,
                screenRegistry: ObserveShellNavigationTestWindow.makeLightweightRegistry(),
                horizontalSizeClass: .compact,
                frame: ObserveShellNavigationTestWindow.compactFrame
            )
            await host.flushSwiftUI()

            for cycle in 0..<100 {
                await runCompactStressCycle(
                    cycle: cycle,
                    router: router,
                    actions: actions,
                    host: host
                )
            }
            await host.teardown()
        }

        @Test("Server switch and revocation clear all paths atomically and cancel in-flight push repopulation")
        func serverSwitchAndRevocationPreventDeferredPushRepopulation() async throws {
            let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
            defer { harness.cleanup() }

            let (prodID, stagingID) = try enrollProdAndStaging(in: harness)
            let probeGate = FakeSuspensionGate()
            configurePushRaceFakes(in: harness, prodID: prodID, stagingID: stagingID, probeGate: probeGate)

            let shellStore = harness.makeShellStore()
            let host = ObserveShellNavigationTestWindow(
                shellStore: shellStore,
                screenRegistry: ObserveShellNavigationTestWindow.makeLightweightRegistry(),
                horizontalSizeClass: .regular,
                frame: ObserveShellNavigationTestWindow.regularFrame
            )
            await host.flushSwiftUI()

            populateAllStacks(on: shellStore.router, prefix: "prod")
            await host.flushSwiftUI()
            #expect(shellStore.router.hasAnyPushedRoutes)

            let inFlightPush = Task { @MainActor in
                await shellStore.handleNotificationOpen(AlertPushNotification(ruleID: "prod/stale-push"))
            }
            await probeGate.waitUntilArrivals()

            await shellStore.switchServer(to: stagingID)
            await host.flushSwiftUI()
            #expect(shellStore.activeServer?.id == stagingID)
            #expect(!shellStore.router.hasAnyPushedRoutes)

            probeGate.open()
            await inFlightPush.value
            await host.flushSwiftUI()
            #expect(shellStore.activeServer?.id == stagingID)
            #expect(!shellStore.router.hasAnyPushedRoutes)

            await verifyRevocationClearsRoutes(shellStore: shellStore, stagingID: stagingID, host: host)
            await host.teardown()
        }
    }

    extension ObserveShellNavigationStressTests {
        private func runRegularStressCycle(
            cycle: Int,
            context: ObserveShellContext,
            actions: DashboardNavigationActions,
            boardStore: DashboardStore,
            host: ObserveShellNavigationTestWindow
        ) async {
            let router = context.router
            let suffix = "r\(cycle)"
            if cycle.isMultiple(of: 10) {
                Task { @MainActor in await boardStore.refresh() }
                Task { @MainActor in await context.dashboardSession.refreshCatalog() }
            }

            router.openMetricsQuery(metricName: "http.latency.\(suffix)", timeRange: .last1Hour)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .metrics)
            #expect(
                router.metricsPath.last
                    == .query(MetricScope(metricName: "http.latency.\(suffix)", timeRange: .last1Hour))
            )

            let depthBeforeDuplicate = router.metricsPath.count
            router.openMetricsQuery(metricName: "http.latency.\(suffix)", timeRange: .last1Hour)
            #expect(router.metricsPath.count == depthBeforeDuplicate)

            #expect(router.popTopRoute())
            await host.flushSwiftUI()
            #expect(router.metricsPath.count == depthBeforeDuplicate - 1)

            await exerciseCrossTabDrillDowns(suffix: suffix, router: router, actions: actions, host: host)

            let nextBoard = cycle.isMultiple(of: 2) ? ObserveShellNavigationTestWindow.checkoutBoardID : .builtInOnCall
            router.applySidebarSelection(.explore(.issues))
            await host.flushSwiftUI()
            #expect(router.selectedTab == .issues)
            #expect(router.issuesPath.last == .issueDetail(groupID: "grp-\(suffix)", timeRange: .last6Hours))
            #expect(router.dashboardsPath.last == .alertDetail(ruleID: "rule-\(suffix)", timeRange: .last1Hour))

            router.applySidebarSelection(.dashboard(nextBoard))
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)

            if cycle.isMultiple(of: 15) {
                router.resetAllStacks()
                await host.flushSwiftUI()
                #expect(!router.hasAnyPushedRoutes)
                #expect(router.selectedDashboardID == .builtInOnCall)
            }
        }

        private func exerciseCrossTabDrillDowns(
            suffix: String,
            router: AppRouter,
            actions: DashboardNavigationActions,
            host: ObserveShellNavigationTestWindow
        ) async {
            actions.openIssueDetail?("grp-\(suffix)", .last6Hours)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .issues)
            #expect(router.issuesPath.last == .issueDetail(groupID: "grp-\(suffix)", timeRange: .last6Hours))

            let scope = LogScope(timeRange: .last1Hour, service: "svc-\(suffix)")
            actions.openScopedLogs?(scope)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .logs)
            #expect(router.logsPath.last == .scoped(scope))

            actions.openTrace?("trace-\(suffix)", .last15Minutes)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .traces)
            #expect(router.tracesPath.last == .traceDetail(traceID: "trace-\(suffix)", timeRange: .last15Minutes))

            actions.openAlertDetail?("rule-\(suffix)", .last1Hour)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)
            #expect(router.dashboardsPath.last == .alertDetail(ruleID: "rule-\(suffix)", timeRange: .last1Hour))
        }

        private func runCompactStressCycle(
            cycle: Int,
            router: AppRouter,
            actions: DashboardNavigationActions,
            host: ObserveShellNavigationTestWindow
        ) async {
            let suffix = "c\(cycle)"
            let checkoutBoard = ObserveShellNavigationTestWindow.checkoutBoardID

            router.openDashboard(checkoutBoard)
            router.openDashboard(checkoutBoard)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)
            #expect(router.dashboardsPath.last == .board(checkoutBoard))

            actions.openAlertDetail?("alert-\(suffix)", .last1Hour)
            await host.flushSwiftUI()
            #expect(router.dashboardsPath.last == .alertDetail(ruleID: "alert-\(suffix)", timeRange: .last1Hour))

            router.openMetricsQuery(metricName: "api.p95.\(suffix)", timeRange: .last6Hours)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .metrics)
            #expect(
                router.metricsPath.last
                    == .query(MetricScope(metricName: "api.p95.\(suffix)", timeRange: .last6Hours))
            )

            actions.openIssueDetail?("grp-\(suffix)", .last1Hour)
            actions.openScopedLogs?(LogScope(timeRange: .last15Minutes, service: "worker-\(suffix)"))
            actions.openTrace?("trace-\(suffix)", .last1Hour)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .traces)

            let tracesBeforeBack = router.tracesPath.count
            router.tracesPath.removeLast()
            await host.flushSwiftUI()
            #expect(router.tracesPath.count == tracesBeforeBack - 1)
            #expect(router.issuesPath.last == .issueDetail(groupID: "grp-\(suffix)", timeRange: .last1Hour))

            if cycle.isMultiple(of: 5) {
                await verifyCompactRegularRoundTrip(
                    cycle: cycle,
                    suffix: suffix,
                    checkoutBoard: checkoutBoard,
                    router: router,
                    host: host
                )
            }

            if cycle.isMultiple(of: 20) {
                router.resetAllStacks()
                await host.flushSwiftUI()
                #expect(!router.hasAnyPushedRoutes)
                #expect(router.selectedDashboardID == .builtInOnCall)
            }
        }

        private func verifyCompactRegularRoundTrip(
            cycle: Int,
            suffix: String,
            checkoutBoard: DashboardCatalogID,
            router: AppRouter,
            host: ObserveShellNavigationTestWindow
        ) async {
            router.selectedTab = cycle.isMultiple(of: 10) ? .dashboards : .metrics
            await host.setLayout(horizontalSizeClass: .regular, frame: ObserveShellNavigationTestWindow.regularFrame)
            #expect(router.selectedDashboardID == checkoutBoard)
            #expect(
                !router.dashboardsPath.contains(where: { route in
                    if case .board = route { return true }
                    return false
                })
            )
            #expect(router.dashboardsPath.last == .alertDetail(ruleID: "alert-\(suffix)", timeRange: .last1Hour))

            await host.setLayout(horizontalSizeClass: .compact, frame: ObserveShellNavigationTestWindow.compactFrame)
            #expect(router.dashboardsPath.first == .board(checkoutBoard))
            #expect(router.dashboardsPath.last == .alertDetail(ruleID: "alert-\(suffix)", timeRange: .last1Hour))
        }

        private func enrollProdAndStaging(in harness: PushShellHarness) throws -> (String, String) {
            let prodID = try harness.enrollServer(
                displayName: "prod",
                url: PushShellHarness.prodURL,
                token: "obs_dev_prod_token_1111111111",
                fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
                activate: true
            )
            let stagingID = try harness.enrollServer(
                displayName: "staging",
                url: PushShellHarness.stagingURL,
                token: "obs_dev_stag_token_2222222222",
                fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
                activate: false
            )
            return (prodID, stagingID)
        }

        private func configurePushRaceFakes(
            in harness: PushShellHarness,
            prodID: String,
            stagingID: String,
            probeGate: FakeSuspensionGate
        ) {
            harness.sessionFactory.setSessionConfigurator { profile, fakes in
                if profile.id == prodID {
                    fakes.alerts.setHandler { _ in
                        try await probeGate.wait()
                        return AlertsSnapshot(states: [], history: [])
                    }
                } else if profile.id == stagingID {
                    fakes.system.setProjectsResponse(.failure(.unauthorized(statusCode: 401, message: "token revoked")))
                }
            }
        }

        private func populateAllStacks(on router: AppRouter, prefix: String) {
            router.openAlertDetail(ruleID: "\(prefix)/r1", timeRange: .last1Hour)
            router.openIssueDetail(groupID: "\(prefix)/g1", timeRange: .last1Hour)
            router.openScopedLogs(LogScope(timeRange: .last1Hour, service: "\(prefix)-api"))
            router.openMetricsQuery(metricName: "\(prefix).cpu", timeRange: .last1Hour)
            router.openTrace(traceID: "\(prefix)-trace-1", timeRange: .last1Hour)
        }

        private func verifyRevocationClearsRoutes(
            shellStore: ObserveAppShellStore,
            stagingID: String,
            host: ObserveShellNavigationTestWindow
        ) async {
            shellStore.router.openAlertDetail(ruleID: "staging/r1", timeRange: .last1Hour)
            shellStore.router.openMetricsQuery(metricName: "staging.mem", timeRange: .last1Hour)
            await host.flushSwiftUI()
            #expect(shellStore.router.hasAnyPushedRoutes)

            await shellStore.handleReenrollmentRequired(
                for: stagingID,
                error: .unauthorized(message: "token revoked")
            )
            await host.flushSwiftUI()
            #expect(!shellStore.router.hasAnyPushedRoutes)
            #expect(shellStore.router.selectedDashboardID == .builtInOnCall)
            if case .enrollment = shellStore.rootRoute {
                // Expected enrollment root route after revocation.
            } else {
                Issue.record("Expected enrollment rootRoute after revocation")
            }
        }
    }
#endif
