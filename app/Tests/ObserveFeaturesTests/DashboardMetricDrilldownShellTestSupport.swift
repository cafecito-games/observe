// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: UINavigationController/UINavigationBar drill-down harness is iOS-only.

    import Foundation
    import ObserveFeatures
    import ObserveKit
    import ObserveTestKit
    import SwiftUI
    import Testing
    import UIKit

    internal enum HostedShellLayout {
        case regular
        case compact

        var sizeClass: UserInterfaceSizeClass {
            self == .regular ? .regular : .compact
        }

        var uiKitSizeClass: UIUserInterfaceSizeClass {
            self == .regular ? .regular : .compact
        }

        var frame: CGRect {
            self == .regular
                ? CGRect(x: 0, y: 0, width: 1_024, height: 768)
                : CGRect(x: 0, y: 0, width: 390, height: 844)
        }
    }

    @MainActor
    internal struct HostedShellContainer {
        let window: UIWindow
        let controller: UIHostingController<AnyView>
    }

    @MainActor
    internal final class CapturedMetricQueryNavigation {
        private(set) var scopes: [MetricScope] = []
        private(set) var widgetTap: (@MainActor () -> Void)?

        func record(scope: MetricScope) {
            scopes.append(scope)
        }

        func captureWidgetTap(_ tap: @escaping @MainActor () -> Void) {
            widgetTap = tap
        }
    }

    @MainActor
    internal enum DashboardMetricDrilldownShellTestSupport {
        private nonisolated static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

        static func makeInstrumentedScreenRegistry(
            captured: CapturedMetricQueryNavigation
        ) throws -> ObserveShellScreenRegistry {
            var rendererRegistry = DashboardWidgetRendererRegistry.metricWidgets()
            let baseStat = try #require(rendererRegistry.registration(for: .known(.stat)))
            rendererRegistry.register(
                .stat,
                registration: DashboardWidgetRegistration(
                    chrome: { renderContext in
                        let chrome = baseStat.chrome?(renderContext) ?? DashboardWidgetCardChrome()
                        if let tapAction = chrome.onTap {
                            captured.captureWidgetTap(tapAction)
                        }
                        return chrome
                    },
                    makeBody: { baseStat.makeBody($0) }
                )
            )
            return ObserveShellScreenRegistry(
                dashboardRendererRegistry: rendererRegistry,
                makeMetricsQuery: makeMetricsQueryHandler(captured: captured)
            )
        }

        static func makeMetricsQueryHandler(
            captured: CapturedMetricQueryNavigation
        ) -> @MainActor (MetricScope, ObserveShellContext) -> AnyView {
            { scope, shellContext in
                captured.record(scope: scope)
                return ObserveShellScreenRegistry.defaultMetricsQuery(
                    scope: scope,
                    context: shellContext
                )
            }
        }

        static func makeEnrolledHarness(
            configureSession: (@Sendable (ServerProfileSnapshot, FakeObserveServices) -> Void)? = nil
        ) throws -> ShellTestHarness {
            let harness = try ShellTestHarness()
            if let configureSession {
                harness.sessionFactory.setSessionConfigurator(configureSession)
            }
            _ = try harness.enrollServer(
                displayName: "prod",
                url: ShellTestHarness.prodURL,
                token: "obs_dev_prod_token_1111111111",
                fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
            )
            return harness
        }

        static func makeCheckoutBoardHarness(
            onMetricsServiceCreated: (@Sendable (FakeMetricService) -> Void)? = nil
        ) throws -> ShellTestHarness {
            let document = makeCheckoutDashboardDocument()
            let record = DashboardRecord(
                name: "checkout-health",
                revision: 3,
                createdAt: baseNow,
                updatedAt: baseNow,
                updatedBy: "oncall",
                document: document,
                rawJSON: Data("{}".utf8)
            )
            let summary = DashboardSummary(
                name: record.name,
                title: document.title,
                project: document.project,
                revision: record.revision,
                updatedAt: record.updatedAt,
                updatedBy: record.updatedBy,
                widgetCount: document.widgetCount
            )
            let metricInfo = MetricNameInfo(
                projectID: "default",
                name: "api.latency_ms",
                type: .distribution,
                unit: "ms",
                seriesCount: 1,
                attributes: [
                    "env": ["prod", "staging"],
                    "service": ["checkout-api", "billing-api"],
                    "route": ["/checkout", "/pay"],
                ]
            )
            return try makeEnrolledHarness { _, fakes in
                fakes.dashboards.setListResponse(.success([summary]))
                fakes.dashboards.setRecordResponse(.success(record))
                fakes.metrics.setMetricQueryHandler { makeMetricResult(name: $0.name) }
                fakes.metrics.setMetricNamesResponse(.success([metricInfo]))
                onMetricsServiceCreated?(fakes.metrics)
            }
        }

        static func makeHostedShell(
            shellStore: ObserveAppShellStore,
            registry: ObserveShellScreenRegistry,
            layout: HostedShellLayout
        ) -> HostedShellContainer {
            let rootView = AnyView(
                ObserveMainShellView(shellStore: shellStore, screenRegistry: registry)
                    .environment(\.horizontalSizeClass, layout.sizeClass)
                    .environment(\.scenePhase, .active)
            )
            let controller = UIHostingController(rootView: rootView)
            controller.traitOverrides.horizontalSizeClass = layout.uiKitSizeClass
            let window = UIWindow(frame: layout.frame)
            window.traitOverrides.horizontalSizeClass = layout.uiKitSizeClass
            window.rootViewController = controller
            controller.beginAppearanceTransition(true, animated: false)
            window.makeKeyAndVisible()
            controller.view.frame = layout.frame
            window.setNeedsLayout()
            window.layoutIfNeeded()
            controller.endAppearanceTransition()
            return HostedShellContainer(window: window, controller: controller)
        }

        static func teardownHostedShell(_ hosted: HostedShellContainer) {
            hosted.controller.beginAppearanceTransition(false, animated: false)
            hosted.window.isHidden = true
            hosted.controller.endAppearanceTransition()
            hosted.window.rootViewController = nil
        }

        static func driveVisibleBackAction(on navigationController: UINavigationController) {
            if let backControl = findBackButtonControl(in: navigationController.navigationBar) {
                backControl.sendActions(for: .touchUpInside)
                return
            }
            _ = navigationController.popViewController(animated: false)
        }

        static func waitForActiveNavigationController(
            in hosted: HostedShellContainer,
            minimumDepth: Int
        ) async throws -> UINavigationController {
            for _ in 0..<80 {
                await pump(hosted)
                let candidates = activeNavigationControllers(from: hosted.controller)
                if let found = candidates.first(where: { $0.viewControllers.count >= minimumDepth }) {
                    return found
                }
            }
            Issue.record("Timed out waiting for hosted UINavigationController with depth >= \(minimumDepth)")
            throw CancellationError()
        }

        static func waitUntil(_ hosted: HostedShellContainer, condition: () -> Bool) async throws {
            for _ in 0..<80 {
                if condition() {
                    return
                }
                await pump(hosted)
            }
            #expect(condition())
        }

        static func pump(_ hosted: HostedShellContainer) async {
            hosted.window.setNeedsLayout()
            hosted.window.layoutIfNeeded()
            try? await Task.sleep(for: .milliseconds(25))
        }

        private static func findBackButtonControl(in view: UIView) -> UIControl? {
            if let control = view as? UIControl {
                if String(describing: type(of: control)).localizedCaseInsensitiveContains("BackButton") {
                    return control
                }
            }
            return view.subviews.lazy.compactMap(findBackButtonControl(in:)).first
        }

        private static func activeNavigationControllers(from root: UIViewController) -> [UINavigationController] {
            if let tabBar = root as? UITabBarController, let selected = tabBar.selectedViewController {
                return activeNavigationControllers(from: selected)
            }
            let direct = (root as? UINavigationController).map { [$0] } ?? []
            let children = root.children.flatMap(activeNavigationControllers(from:))
            return direct + children
        }

        private static func makeCheckoutDashboardDocument() -> DashboardDocument {
            let statWidget = DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
                kind: .known(.stat),
                title: "API Latency p99",
                metric: "api.latency_ms",
                whereFilters: ["env": "$env", "service": "checkout-api"],
                groupBy: ["route"],
                top: 5,
                aggregation: .p99
            )
            let collapsedWidget = DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "deep-dive", rowIndex: 0, widgetIndex: 0),
                kind: .known(.stat),
                title: "Error Count",
                metric: "http.errors",
                aggregation: .sum
            )
            return DashboardDocument(
                version: 1,
                dashboard: "checkout-health",
                title: "Checkout Health",
                range: "1h",
                variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
                sections: [
                    DashboardSection(
                        id: "overview",
                        title: "Overview",
                        rows: [DashboardRow(height: .medium, widgets: [statWidget])]
                    ),
                    DashboardSection(
                        id: "deep-dive",
                        title: "Deep Dive",
                        rows: [DashboardRow(height: .medium, widgets: [collapsedWidget])]
                    ),
                ]
            )
        }

        private nonisolated static func makeMetricResult(name: String) -> MetricQueryResult {
            let start = baseNow.addingTimeInterval(-180)
            let end = baseNow.addingTimeInterval(-60)
            let points = [
                MetricPoint(timestamp: start, values: ["p99": 210, "sum": 12], count: 10),
                MetricPoint(timestamp: end, values: ["p99": 245, "sum": 15], count: 10),
            ]
            let series = MetricSeries(
                name: name,
                type: .distribution,
                unit: "ms",
                labels: ["service": "checkout-api"],
                points: points,
                summary: ["p99": 245, "sum": 27]
            )
            return MetricQueryResult(name: name, from: start, to: end, step: 60, series: [series])
        }
    }
#endif
