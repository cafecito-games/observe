// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Adaptive five-tab app shell switching between a compact `TabView` on iPhone and a regular
/// `NavigationSplitView` sidebar on iPad, with independent preserved `NavigationStack`s per tab.
@MainActor
public struct ObserveMainShellView: View {
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.scenePhase) private var scenePhase

    @Bindable private var shellStore: ObserveAppShellStore
    @Bindable private var router: AppRouter
    @Bindable private var pushCoordinator: PushNotificationCoordinator
    private let screenRegistry: ObserveShellScreenRegistry

    public init(
        shellStore: ObserveAppShellStore,
        screenRegistry: ObserveShellScreenRegistry = .default
    ) {
        self.shellStore = shellStore
        self.router = shellStore.router
        self.pushCoordinator = shellStore.pushCoordinator
        self.screenRegistry = screenRegistry
    }

    public var body: some View {
        Group {
            if let context = shellStore.makeShellContext() {
                adaptiveShell(context: context)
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

    @ViewBuilder
    private func adaptiveShell(context: ObserveShellContext) -> some View {
        switch ObserveShellLayoutMode.resolve(horizontalSizeClass: horizontalSizeClass) {
        case .compactTabs:
            compactTabShell(context: context)
        case .regularSplitView:
            regularSplitViewShell(context: context)
        }
    }

    private func compactTabShell(context: ObserveShellContext) -> some View {
        TabView(selection: $router.selectedTab) {
            ForEach(ObserveTab.allCases) { tab in
                tabStack(for: tab, context: context)
                    .tabItem {
                        Label(tab.title, systemImage: tab.systemImage)
                    }
                    .tag(tab)
            }
        }
        .tint(ObserveColors.accent)
    }

    private func regularSplitViewShell(context: ObserveShellContext) -> some View {
        NavigationSplitView {
            List(ObserveTab.allCases, selection: splitViewSelection) { tab in
                Label(tab.title, systemImage: tab.systemImage)
                    .tag(tab)
            }
            .listStyle(.sidebar)
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundSecondary)
            .navigationTitle("Observe")
        } detail: {
            tabStack(for: router.selectedTab, context: context)
                .id(router.selectedTab)
        }
        .tint(ObserveColors.accent)
    }

    private var splitViewSelection: Binding<ObserveTab?> {
        Binding(
            get: { router.selectedTab },
            set: { newTab in
                if let newTab {
                    router.selectedTab = newTab
                }
            }
        )
    }

    @ViewBuilder
    private func tabStack(for tab: ObserveTab, context: ObserveShellContext) -> some View {
        switch tab {
        case .now:
            makeStack(path: $router.nowPath, root: screenRegistry.makeNowRoot(context)) { route in
                nowDestination(for: route, context: context)
            }
        case .issues:
            makeStack(path: $router.issuesPath, root: screenRegistry.makeIssuesRoot(context)) { route in
                issuesDestination(for: route, context: context)
            }
        case .logs:
            makeStack(path: $router.logsPath, root: screenRegistry.makeLogsRoot(context)) { route in
                logsDestination(for: route, context: context)
            }
        case .metrics:
            makeStack(path: $router.metricsPath, root: screenRegistry.makeMetricsRoot(context)) { route in
                metricsDestination(for: route, context: context)
            }
        case .traces:
            makeStack(path: $router.tracesPath, root: screenRegistry.makeTracesRoot(context)) { route in
                tracesDestination(for: route, context: context)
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
            ObserveServerSwitcherView(shellStore: shellStore)
        }
    }

    private func nowDestination(for route: NowRoute, context: ObserveShellContext) -> AnyView {
        switch route {
        case .alertDetail(let ruleID, let timeRange):
            return screenRegistry.makeAlertDetail(ruleID, timeRange, context)
        }
    }

    private func issuesDestination(for route: IssuesRoute, context: ObserveShellContext) -> AnyView {
        switch route {
        case .issueDetail(let groupID, let timeRange):
            return screenRegistry.makeIssueDetail(groupID, timeRange, context)
        }
    }

    private func logsDestination(for route: LogsRoute, context: ObserveShellContext) -> AnyView {
        switch route {
        case .scoped(let scope):
            return screenRegistry.makeScopedLogs(scope, context)
        }
    }

    private func metricsDestination(for route: MetricsRoute, context: ObserveShellContext) -> AnyView {
        switch route {
        case .query(let metricName, let timeRange):
            return screenRegistry.makeMetricsQuery(metricName, timeRange, context)
        }
    }

    private func tracesDestination(for route: TracesRoute, context: ObserveShellContext) -> AnyView {
        switch route {
        case .traceDetail(let traceID, let timeRange):
            return screenRegistry.makeTraceDetail(traceID, timeRange, context)
        }
    }
}
