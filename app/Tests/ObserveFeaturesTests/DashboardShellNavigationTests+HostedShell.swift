// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: hosted compact/regular size-class switching is iOS/iPadOS-only.

    import Foundation
    import ObserveKit
    import ObserveTestKit
    import SwiftUI
    import Testing

    @testable import ObserveFeatures

    extension DashboardShellNavigationTests {
        @Test("Hosted shell agrees on destination and path across regular, compact, Back, and size classes")
        @MainActor
        func hostedShellDestinationAndPathAgreementAcrossLayouts() async throws {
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
            var renderedEvents: [String] = []
            let registry = ObserveShellNavigationTestWindow.makeLightweightRegistry { event in
                renderedEvents.append(event)
            }

            let host = ObserveShellNavigationTestWindow(
                shellStore: shellStore,
                screenRegistry: registry,
                horizontalSizeClass: .regular,
                frame: CGRect(x: 0, y: 0, width: 1_194, height: 834)
            )
            await host.flushSwiftUI()

            let checkoutBoard = ObserveShellNavigationTestWindow.checkoutBoardID
            let logScope = LogScope(timeRange: .last1Hour, service: "billing-api")

            await verifyAllRegularRoutes(
                router: router,
                host: host,
                checkoutBoard: checkoutBoard,
                logScope: logScope,
                renderedEvents: { renderedEvents }
            )

            await verifyBackAndSizeClassTransitions(
                shellStore: shellStore,
                host: host,
                checkoutBoard: checkoutBoard,
                logScope: logScope,
                renderedEvents: { renderedEvents }
            )

            await host.teardown()
        }

        @MainActor
        private func verifyAllRegularRoutes(
            router: AppRouter,
            host: ObserveShellNavigationTestWindow,
            checkoutBoard: DashboardCatalogID,
            logScope: LogScope,
            renderedEvents: () -> [String]
        ) async {
            router.selectDashboard(checkoutBoard)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)
            #expect(router.selectedDashboardID == checkoutBoard)
            #expect(router.dashboardsPath.isEmpty)
            #expect(renderedEvents().contains("board:checkout-health"))

            router.openAlertDetail(ruleID: "checkout/latency", timeRange: .last1Hour)
            await host.flushSwiftUI()
            #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency", timeRange: .last1Hour)])
            #expect(renderedEvents().contains("alert:checkout/latency"))

            router.openIssueDetail(groupID: "grp-101", timeRange: .last6Hours)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .issues)
            #expect(router.issuesPath == [.issueDetail(groupID: "grp-101", timeRange: .last6Hours)])
            #expect(renderedEvents().contains("issue:grp-101"))

            router.openScopedLogs(logScope)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .logs)
            #expect(router.logsPath == [.scoped(logScope)])
            #expect(renderedEvents().contains("logs:billing-api"))

            router.openMetricsQuery(metricName: "billing.p99", timeRange: .last24Hours)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .metrics)
            #expect(router.metricsPath == [.query(MetricScope(metricName: "billing.p99", timeRange: .last24Hours))])
            #expect(renderedEvents().contains("metric:billing.p99"))

            router.openTrace(traceID: "trace-505", timeRange: .last15Minutes)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .traces)
            #expect(router.tracesPath == [.traceDetail(traceID: "trace-505", timeRange: .last15Minutes)])
            #expect(renderedEvents().contains("trace:trace-505"))
        }

        @MainActor
        private func verifyBackAndSizeClassTransitions(
            shellStore: ObserveAppShellStore,
            host: ObserveShellNavigationTestWindow,
            checkoutBoard: DashboardCatalogID,
            logScope: LogScope,
            renderedEvents: () -> [String]
        ) async {
            let router = shellStore.router
            // Back pops only Trace route while keeping all other tab stacks preserved.
            #expect(router.popTopRoute())
            await host.flushSwiftUI()
            #expect(router.tracesPath.isEmpty)
            #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency", timeRange: .last1Hour)])
            #expect(router.issuesPath == [.issueDetail(groupID: "grp-101", timeRange: .last6Hours)])
            #expect(router.logsPath == [.scoped(logScope)])
            #expect(router.metricsPath == [.query(MetricScope(metricName: "billing.p99", timeRange: .last24Hours))])

            // Switch back to Dashboards, then resize Regular -> Compact -> Regular with pushed alert route.
            router.applySidebarSelection(.dashboard(checkoutBoard))
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)
            #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency", timeRange: .last1Hour)])

            await host.setLayout(horizontalSizeClass: .compact, frame: ObserveShellNavigationTestWindow.compactFrame)
            #expect(
                router.dashboardsPath == [
                    .board(checkoutBoard),
                    .alertDetail(ruleID: "checkout/latency", timeRange: .last1Hour),
                ]
            )
            #expect(renderedEvents().contains("root:catalog"))

            await host.setLayout(horizontalSizeClass: .regular, frame: CGRect(x: 0, y: 0, width: 1_194, height: 834))
            #expect(router.selectedDashboardID == checkoutBoard)
            #expect(router.dashboardsPath == [.alertDetail(ruleID: "checkout/latency", timeRange: .last1Hour)])

            // Push notification deep-link replaces Dashboards stack cleanly.
            let notification = AlertPushNotification(ruleID: "push/oom")
            await shellStore.handleNotificationOpen(notification)
            await host.flushSwiftUI()
            #expect(router.selectedTab == .dashboards)
            #expect(router.dashboardsPath == [.alertDetail(ruleID: "push/oom", timeRange: notification.timeRange)])
            #expect(renderedEvents().contains("alert:push/oom"))
        }
    }
#endif
