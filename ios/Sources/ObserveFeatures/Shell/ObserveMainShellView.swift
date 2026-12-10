// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Adaptive five-tab app shell switching between a compact `TabView` (Dashboards, Issues, Logs,
/// Metrics, Traces) on iPhone and a regular two-section `NavigationSplitView` sidebar (`DASHBOARDS`
/// above `EXPLORE`) on iPad, with independent preserved `NavigationStack`s per destination.
@MainActor
public struct ObserveMainShellView: View {
    @Environment(\.scenePhase) private var scenePhase

    @Bindable private var shellStore: ObserveAppShellStore
    @Bindable private var pushCoordinator: PushNotificationCoordinator
    private let screenRegistry: ObserveShellScreenRegistry

    public init(
        shellStore: ObserveAppShellStore,
        screenRegistry: ObserveShellScreenRegistry = .default
    ) {
        self.shellStore = shellStore
        self.pushCoordinator = shellStore.pushCoordinator
        self.screenRegistry = screenRegistry
    }

    public var body: some View {
        Group {
            if let context = shellStore.makeShellContext() {
                ObserveAdaptiveShellContentView(
                    context: context,
                    router: context.router,
                    screenRegistry: screenRegistry
                )
                .id(shellStore.serverSessionToken)
            } else {
                ObserveLoadingView(title: "Connecting to server…")
                    .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            }
        }
        .sheet(
            isPresented: $shellStore.isPresentingAddServerSheet,
            onDismiss: {
                Task {
                    await shellStore.syncProfilesAfterAddServerDismissal()
                }
            },
            content: {
                EnrollmentFlowView(
                    store: shellStore.makeEnrollmentStore(),
                    onCancel: {
                        shellStore.dismissAddServerSheet()
                    },
                    onComplete: { summary in
                        Task {
                            await shellStore.handleEnrollmentCompleted(summary)
                        }
                    }
                )
                .id(shellStore.enrollmentPresentationID)
            }
        )
        .background(
            Color.clear
                .sheet(
                    isPresented: $pushCoordinator.isPresentingPermissionPrompt,
                    onDismiss: {
                        if pushCoordinator.canRequestPermission {
                            pushCoordinator.dismissPermissionPrompt()
                        }
                    },
                    content: {
                        PushPermissionPromptView(coordinator: pushCoordinator)
                    }
                )
        )
        .background(
            Color.clear
                .sheet(
                    isPresented: $pushCoordinator.isPresentingNotificationSettings,
                    content: {
                        PushNotificationSettingsView(
                            coordinator: pushCoordinator,
                            activeServerName: shellStore.activeServer?.displayName
                        )
                    }
                )
        )
        .background(
            Color.clear
                .sheet(
                    isPresented: $shellStore.isPresentingGitHubSettings,
                    content: {
                        if let gitHubStore = shellStore.makeGitHubIntegrationStore() {
                            GitHubIntegrationSettingsView(
                                store: gitHubStore,
                                activeServerName: shellStore.activeServer?.displayName,
                                serverURL: shellStore.activeServer?.baseURL,
                                onDismiss: {
                                    shellStore.dismissGitHubSettings()
                                }
                            )
                            .id(shellStore.gitHubSettingsPresentationID)
                        }
                    }
                )
        )
        .task {
            await shellStore.handleSceneDidBecomeActive()
        }
        .onChange(of: scenePhase) { _, newPhase in
            guard newPhase == .active else {
                return
            }
            Task {
                await shellStore.handleSceneDidBecomeActive()
            }
        }
    }
}

@MainActor
private struct ObserveAdaptiveShellContentView: View {
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.openURL) private var openURL

    let context: ObserveShellContext
    @Bindable var router: AppRouter
    let screenRegistry: ObserveShellScreenRegistry

    @State private var lastLayoutMode: ObserveShellLayoutMode?

    private var layoutMode: ObserveShellLayoutMode {
        ObserveShellLayoutMode.resolve(horizontalSizeClass: horizontalSizeClass)
    }

    var body: some View {
        let glanceController = context.dashboardSession.glanceController

        adaptiveShell
            .onAppear {
                reconcileLayoutMode(to: layoutMode)
            }
            .onChange(of: layoutMode) { _, nextMode in
                reconcileLayoutMode(to: nextMode)
                if nextMode == .compactTabs {
                    glanceController.handleWidthModeChange(.compact)
                }
            }
            .onChange(of: router.selectedDashboardID) { _, nextBoardID in
                if glanceController.isPresented && glanceController.activeBoardID != nextBoardID {
                    glanceController.exit(reason: .boardSwitch)
                }
            }
            .onChange(of: router.selectedTab) { _, nextTab in
                if glanceController.isPresented && nextTab != .dashboards {
                    glanceController.exit(reason: .boardSwitch)
                }
            }
            .onChange(of: context.dashboardSession.catalogStore.catalogState) { _, _ in
                router.reconcileSelectedDashboard(against: context.dashboardSession.catalogStore)
                context.dashboardSession.pruneRemovedBoardStores(keeping: router.selectedDashboardID)
            }
            .fullScreenCover(
                isPresented: Binding(
                    get: { glanceController.isPresented },
                    set: { presented in
                        if !presented {
                            glanceController.exit(reason: .userClose)
                        }
                    }
                )
            ) {
                DashboardGlanceView(
                    controller: glanceController,
                    serverURL: context.activeServer.baseURL,
                    rendererRegistry: screenRegistry.dashboardRendererRegistry,
                    navigation: DashboardNavigationActions(
                        router: router,
                        openExternalURL: { url in
                            openURL(url)
                        }
                    ),
                    onReenroll: { error in
                        context.handleReenrollmentRequired(for: error)
                    }
                )
            }
    }

    @ViewBuilder
    private var adaptiveShell: some View {
        switch layoutMode {
        case .compactTabs:
            compactTabShell
        case .regularSplitView:
            regularSplitViewShell
        }
    }

    private func reconcileLayoutMode(to nextMode: ObserveShellLayoutMode) {
        router.reconcileDashboardNavigation(from: lastLayoutMode, to: nextMode)
        lastLayoutMode = nextMode
    }

    private var compactTabShell: some View {
        TabView(selection: $router.selectedTab) {
            ForEach(ObserveTab.allCases) { tab in
                tabStack(for: tab)
                    .tabItem {
                        Label(tab.title, systemImage: tab.systemImage)
                    }
                    .tag(tab)
            }
        }
        .tint(ObserveColors.accent)
    }

    private var regularSplitViewShell: some View {
        NavigationSplitView {
            DashboardSidebarView(
                context: context,
                selection: splitViewSelection
            )
        } detail: {
            regularDetailStack
                .id(router.selectedTab)
        }
        .tint(ObserveColors.accent)
    }

    private var splitViewSelection: Binding<ObserveSidebarSelection?> {
        Binding(
            get: { router.sidebarSelection },
            set: { newSelection in
                if let newSelection {
                    router.applySidebarSelection(newSelection)
                }
            }
        )
    }

    @ViewBuilder
    private var regularDetailStack: some View {
        switch router.selectedTab {
        case .dashboards:
            makeStack(
                path: $router.dashboardsPath,
                root: AnyView(
                    screenRegistry.makeDashboardViewer(router.selectedDashboardID, context)
                        .id(router.selectedDashboardID)
                )
            ) { route in
                dashboardsDestination(for: route)
            }
        case .issues,
            .logs,
            .metrics,
            .traces:
            tabStack(for: router.selectedTab)
        }
    }

    @ViewBuilder
    private func tabStack(for tab: ObserveTab) -> some View {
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
    private var serverSwitcherToolbarItem: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            ObserveServerSwitcherView(shellStore: context.shellStore)
        }
    }

    private func dashboardsDestination(for route: DashboardRoute) -> AnyView {
        switch route {
        case .board(let boardID):
            return screenRegistry.makeDashboardViewer(boardID, context)
        case .alertDetail(let ruleID, let timeRange):
            return screenRegistry.makeAlertDetail(ruleID, timeRange, context)
        }
    }

    private func issuesDestination(for route: IssuesRoute) -> AnyView {
        switch route {
        case .issueDetail(let groupID, let timeRange):
            return screenRegistry.makeIssueDetail(groupID, timeRange, context)
        }
    }

    private func logsDestination(for route: LogsRoute) -> AnyView {
        switch route {
        case .scoped(let scope):
            return screenRegistry.makeScopedLogs(scope, context)
        }
    }

    private func metricsDestination(for route: MetricsRoute) -> AnyView {
        switch route {
        case .query(let metricName, let timeRange):
            return screenRegistry.makeMetricsQuery(metricName, timeRange, context)
        }
    }

    private func tracesDestination(for route: TracesRoute) -> AnyView {
        switch route {
        case .traceDetail(let traceID, let timeRange):
            return screenRegistry.makeTraceDetail(traceID, timeRange, context)
        }
    }
}
