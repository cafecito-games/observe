// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

#if os(macOS)
    import AppKit
#endif

/// Adaptive five-tab app shell switching between a compact `TabView` (Dashboards, Issues, Logs,
/// Metrics, Traces) on iPhone and a regular two-section `NavigationSplitView` sidebar on iPad and
/// macOS, with independent preserved `NavigationStack`s per destination.
@MainActor
public struct ObserveMainShellView: View {
    @Environment(\.observeEffectiveScenePhase) private var scenePhase

    @Bindable private var shellStore: ObserveAppShellStore
    @Bindable private var pushCoordinator: PushNotificationCoordinator
    private let screenRegistry: ObserveShellScreenRegistry
    private let macCoordinator: ObserveMacAppCoordinator?

    public init(
        shellStore: ObserveAppShellStore,
        screenRegistry: ObserveShellScreenRegistry = .default,
        macCoordinator: ObserveMacAppCoordinator? = nil
    ) {
        self.shellStore = shellStore
        self.pushCoordinator = shellStore.pushCoordinator
        self.screenRegistry = screenRegistry
        self.macCoordinator = macCoordinator
    }

    public var body: some View {
        Group {
            if let context = shellStore.makeShellContext() {
                ObserveAdaptiveShellContentView(
                    context: context,
                    router: context.router,
                    screenRegistry: screenRegistry,
                    macCoordinator: macCoordinator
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
        #if os(macOS)
            .sheet(
                isPresented: Binding(
                    get: { macCoordinator?.isPresentingKeyboardShortcuts == true },
                    set: { presented in
                        if !presented {
                            macCoordinator?.isPresentingKeyboardShortcuts = false
                        }
                    }
                )
            ) {
                ObserveKeyboardShortcutsSheet {
                    macCoordinator?.isPresentingKeyboardShortcuts = false
                }
            }
        #endif
        .task {
            // When coordinated by ObserveMacAppCoordinator, app-level NSApplication.didBecomeActive
            // runs handleSceneDidBecomeActive once across all windows (§4.1.4).
            if macCoordinator == nil {
                await shellStore.handleSceneDidBecomeActive()
            }
        }
        .onChange(of: scenePhase) { _, newPhase in
            guard newPhase == .active, macCoordinator == nil else {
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
    @Environment(\.observeEffectiveScenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    #if os(macOS)
        @Environment(\.openWindow) internal var openWindow
    #endif

    let context: ObserveShellContext
    @Bindable var router: AppRouter
    let screenRegistry: ObserveShellScreenRegistry
    let macCoordinator: ObserveMacAppCoordinator?

    @State private var lastLayoutMode: ObserveShellLayoutMode?
    @State internal var splitViewVisibility: NavigationSplitViewVisibility = .automatic
    @State internal var sidebarFilterFocusTrigger: Int = 0

    private var layoutMode: ObserveShellLayoutMode {
        ObserveShellLayoutMode.resolve(horizontalSizeClass: horizontalSizeClass)
    }

    internal var editSceneController: DashboardEditSceneController {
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
            #if os(macOS)
                .focusedSceneValue(\.observeWindowCommandTarget, makeWindowCommandTarget())
            #endif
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
                    #if os(macOS)
                        .navigationSplitViewColumnWidth(min: 220, ideal: 248, max: 320)
                    #endif
            } else {
                DashboardSidebarView(
                    context: context,
                    selection: splitViewSelection,
                    sidebarVisibility: splitViewVisibility,
                    filterFocusTrigger: sidebarFilterFocusTrigger
                )
                #if os(macOS)
                    .navigationSplitViewColumnWidth(min: 220, ideal: 248, max: 320)
                #endif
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
        #if os(macOS)
            .frame(
                minWidth: editSceneController.isEditing ? 1_120 : 900,
                minHeight: editSceneController.isEditing ? 680 : 600
            )
        #endif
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
            #if !os(macOS)
                .toolbar {
                    serverSwitcherToolbarItem
                }
            #endif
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
}
