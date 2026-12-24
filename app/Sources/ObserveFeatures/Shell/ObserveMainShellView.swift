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
                .observeSheetSizing(.enrollment, showDragIndicatorOnIOS: false)
            }
        )
        .background(
            Color.clear
                .sheet(
                    isPresented: $pushCoordinator.isPresentingPermissionPrompt,
                    onDismiss: {
                        if pushCoordinator.canRequestPermission { pushCoordinator.dismissPermissionPrompt() }
                    },
                    content: { PushPermissionPromptView(coordinator: pushCoordinator) }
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
                                onDismiss: { shellStore.dismissGitHubSettings() }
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
internal struct ObserveAdaptiveShellContentView: View {
    @Environment(\.observeHorizontalSizeClass) private var horizontalSizeClass
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL

    let context: ObserveShellContext
    @Bindable var router: AppRouter
    let screenRegistry: ObserveShellScreenRegistry

    @State private var lastLayoutMode: ObserveShellLayoutMode?
    @State private var splitViewVisibility: NavigationSplitViewVisibility = .automatic

    private var layoutMode: ObserveShellLayoutMode {
        ObserveShellLayoutMode.resolve(horizontalSizeClass: horizontalSizeClass)
    }

    private var editSceneController: DashboardEditSceneController {
        context.dashboardSession.editSceneController
    }

    var body: some View {
        let glanceController = context.dashboardSession.glanceController

        adaptiveShell
            .onAppear {
                reconcileLayoutMode(to: layoutMode)
            }
            .onChange(of: layoutMode) { _, nextMode in
                reconcileLayoutMode(to: nextMode)
                let widthMode: DashboardLayoutWidthMode =
                    nextMode == .regularSplitView ? .regular : .compact
                editSceneController.handleWidthModeChange(widthMode)
                if nextMode == .compactTabs {
                    glanceController.handleWidthModeChange(.compact)
                }
            }
            .onChange(of: scenePhase) { _, newPhase in
                editSceneController.handleScenePhaseChange(newPhase)
            }
            .onChange(of: editSceneController.restoredSidebarVisibility) { _, restored in
                if let restored {
                    splitViewVisibility = restored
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
            .modifier(
                ObserveGlancePresentationModifier(
                    glanceController: glanceController,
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
            )
            .modifier(
                ObserveDashboardLifecycleModalsModifier(
                    context: context,
                    router: router,
                    splitViewVisibility: splitViewVisibility
                )
            )
    }

    @ViewBuilder
    private var adaptiveShell: some View {
        #if os(iOS)
            switch layoutMode {
            case .compactTabs:
                compactTabShell
            case .regularSplitView:
                regularSplitViewShell
            }
        #else
            // Unreachable compact shell: macOS always resolves ObserveShellLayoutMode.regularSplitView.
            regularSplitViewShell
        #endif
    }

    private func reconcileLayoutMode(to nextMode: ObserveShellLayoutMode) {
        router.reconcileDashboardNavigation(from: lastLayoutMode, to: nextMode)
        lastLayoutMode = nextMode
    }

    #if os(iOS)
        // Reviewed omission on macOS: compact TabView shell is unreachable because macOS always
        // resolves ObserveShellLayoutMode.regularSplitView.
        private var compactTabShell: some View {
            ZStack {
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

                if editSceneController.isCompactWidthPaused, let editContext = editSceneController.activeContext {
                    DashboardCompactWidthPauseView(
                        title: editContext.session.draft.title,
                        isDirty: editContext.session.isDirty,
                        canSaveLocal: editContext.canCommitLocally,
                        onSaveLocal: {
                            editSceneController.chooseSaveLocalAndExit()
                        },
                        onDiscardAndView: {
                            editSceneController.chooseDiscardAndExit()
                        }
                    )
                }
            }
        }
    #endif

    private var regularSplitViewShell: some View {
        NavigationSplitView(columnVisibility: $splitViewVisibility) {
            if let editContext = editSceneController.activeContext {
                DashboardWidgetPaletteView(controller: editContext.canvasController)
                    .navigationTitle("Widgets")
                    .observeNavigationTitleDisplayMode(.inline)
            } else {
                DashboardSidebarView(
                    context: context,
                    selection: splitViewSelection,
                    sidebarVisibility: splitViewVisibility
                )
            }
        } detail: {
            if let editContext = editSceneController.activeContext {
                DashboardEditWorkspaceView(
                    sceneController: editSceneController,
                    context: editContext,
                    shellContext: context
                )
            } else {
                regularDetailStack
            }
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

    private var regularDetailPathBinding: Binding<[ObserveRegularDetailRoute]> {
        Binding(
            get: { router.regularDetailPath },
            set: { newPath in
                router.applyRegularDetailPath(newPath)
            }
        )
    }

    private var regularDetailStack: some View {
        NavigationStack(path: regularDetailPathBinding) {
            ObserveRegularDetailRootView(
                selectedTab: router.selectedTab,
                selectedDashboardID: router.selectedDashboardID,
                context: context,
                screenRegistry: screenRegistry
            )
            .toolbar {
                serverSwitcherToolbarItem
            }
            .navigationDestination(for: ObserveRegularDetailRoute.self) { route in
                regularDetailDestination(for: route)
            }
        }
        .transaction { transaction in
            if router.lastTransitionChangedTab {
                transaction.disablesAnimations = true
            }
        }
    }

    private func regularDetailDestination(for route: ObserveRegularDetailRoute) -> AnyView {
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
        ToolbarItem(placement: .primaryAction) {
            ObserveServerSwitcherView(shellStore: context.shellStore)
        }
    }
}
