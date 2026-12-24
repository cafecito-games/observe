// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: UIWindow/UITraitCollection compact-regular rotation harness is iOS-only.

    import Foundation
    import ObserveKit
    import ObserveTestKit
    import SwiftUI
    import UIKit

    @testable import ObserveFeatures

    /// Shared UIKit `UIWindow` + `UIHostingController` harness for rendering `ObserveMainShellView`
    /// with live SwiftUI `NavigationSplitView` and `TabView` state updates.
    @MainActor
    internal final class ObserveShellNavigationTestWindow {
        internal static let regularFrame = CGRect(x: 0, y: 0, width: 1_366, height: 1_024)
        internal static let compactFrame = CGRect(x: 0, y: 0, width: 393, height: 852)
        internal static let checkoutBoardID = DashboardCatalogID(source: .published, stableID: "checkout-health")

        @MainActor
        @Observable
        internal final class EnvironmentState {
            var horizontalSizeClass: UserInterfaceSizeClass

            init(horizontalSizeClass: UserInterfaceSizeClass) {
                self.horizontalSizeClass = horizontalSizeClass
            }
        }

        @MainActor
        internal struct ContainerView: View {
            let shellStore: ObserveAppShellStore
            let screenRegistry: ObserveShellScreenRegistry
            let environmentState: EnvironmentState

            var body: some View {
                ObserveMainShellView(
                    shellStore: shellStore,
                    screenRegistry: screenRegistry
                )
                .environment(\.horizontalSizeClass, environmentState.horizontalSizeClass)
            }
        }

        let window: UIWindow
        let hostingController: UIHostingController<ContainerView>
        let environmentState: EnvironmentState

        init(
            shellStore: ObserveAppShellStore,
            screenRegistry: ObserveShellScreenRegistry,
            horizontalSizeClass: UserInterfaceSizeClass,
            frame: CGRect
        ) {
            let envState = EnvironmentState(horizontalSizeClass: horizontalSizeClass)
            let container = ContainerView(
                shellStore: shellStore,
                screenRegistry: screenRegistry,
                environmentState: envState
            )
            let controller = UIHostingController(rootView: container)
            controller.traitOverrides.horizontalSizeClass = Self.uiKitSizeClass(for: horizontalSizeClass)

            let hostWindow = UIWindow(frame: frame)
            hostWindow.rootViewController = controller
            hostWindow.makeKeyAndVisible()
            controller.view.frame = hostWindow.bounds
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()

            self.environmentState = envState
            self.hostingController = controller
            self.window = hostWindow
        }

        func setLayout(horizontalSizeClass: UserInterfaceSizeClass, frame: CGRect) async {
            environmentState.horizontalSizeClass = horizontalSizeClass
            hostingController.traitOverrides.horizontalSizeClass = Self.uiKitSizeClass(for: horizontalSizeClass)
            window.frame = frame
            hostingController.view.frame = window.bounds
            await flushSwiftUI(waitForRunLoop: true)
        }

        func flushSwiftUI(waitForRunLoop: Bool = false) async {
            hostingController.view.setNeedsLayout()
            hostingController.view.layoutIfNeeded()
            CATransaction.flush()
            if waitForRunLoop {
                try? await Task.sleep(for: .milliseconds(2))
            } else {
                await Task.yield()
            }
            hostingController.view.layoutIfNeeded()
            CATransaction.flush()
        }

        func teardown() async {
            window.isHidden = true
            window.rootViewController = nil
            CATransaction.flush()
            await Task.yield()
        }

        static func configurePublishedCheckoutCatalog(in harness: ShellTestHarness) {
            harness.sessionFactory.setSessionConfigurator { _, fakes in
                fakes.dashboards.setListResponse(
                    .success([
                        DashboardSummary(
                            name: "checkout-health",
                            title: "Checkout Health",
                            project: "checkout",
                            revision: 1,
                            updatedAt: Date(timeIntervalSince1970: 1_765_200_000),
                            updatedBy: "oncall",
                            widgetCount: 2
                        )
                    ])
                )
            }
        }

        static func makeLightweightRegistry(
            onRender: (@MainActor (String) -> Void)? = nil
        ) -> ObserveShellScreenRegistry {
            ObserveShellScreenRegistry(
                makeDashboardsCatalogRoot: { _ in
                    onRender?("root:catalog")
                    return AnyView(Text("Dashboards Catalog"))
                },
                makeDashboardViewer: { boardID, _ in
                    onRender?("board:\(boardID.stableID)")
                    return AnyView(Text("Board \(boardID.stableID)"))
                },
                makeAlertDetail: { ruleID, _, _ in
                    onRender?("alert:\(ruleID)")
                    return AnyView(Text("Alert \(ruleID)"))
                },
                makeIssuesRoot: { _ in
                    onRender?("root:issues")
                    return AnyView(Text("Issues Root"))
                },
                makeIssueDetail: { groupID, _, _ in
                    onRender?("issue:\(groupID)")
                    return AnyView(Text("Issue \(groupID)"))
                },
                makeLogsRoot: { _ in
                    onRender?("root:logs")
                    return AnyView(Text("Logs Root"))
                },
                makeScopedLogs: { scope, _ in
                    onRender?("logs:\(scope.service ?? "all")")
                    return AnyView(Text("Logs \(scope.service ?? "all")"))
                },
                makeMetricsRoot: { _ in
                    onRender?("root:metrics")
                    return AnyView(Text("Metrics Root"))
                },
                makeMetricsQuery: { scope, _ in
                    onRender?("metric:\(scope.metricName ?? "all")")
                    return AnyView(Text("Metric \(scope.metricName ?? "all")"))
                },
                makeTracesRoot: { _ in
                    onRender?("root:traces")
                    return AnyView(Text("Traces Root"))
                },
                makeTraceDetail: { traceID, _, _ in
                    onRender?("trace:\(traceID)")
                    return AnyView(Text("Trace \(traceID)"))
                }
            )
        }

        private static func uiKitSizeClass(for sizeClass: UserInterfaceSizeClass) -> UIUserInterfaceSizeClass {
            switch sizeClass {
            case .regular:
                return .regular
            case .compact:
                return .compact
            @unknown default:
                return .compact
            }
        }
    }
#endif
