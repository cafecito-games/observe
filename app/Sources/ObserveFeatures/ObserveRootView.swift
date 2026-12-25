// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftData
import SwiftUI

/// Namespace for feature stores and screen modules.
public enum ObserveFeaturesModule: Sendable {
    public static let name = "ObserveFeatures"
    public static let coreModuleName = ObserveKitModule.name
    public static let uiModuleName = ObserveUIModule.name
}

/// Root app view resolving initial routing synchronously with zero screen flash between the
/// enrolment flow (when no server is enrolled or credentials were revoked) and the adaptive
/// five-tab shell.
///
/// Fails closed if durable SwiftData storage cannot be opened instead of silently falling back
/// to an ephemeral in-memory store that would lose profiles across launches and orphan Keychain
/// credentials.
@MainActor
public struct ObserveRootView: View {
    @State internal var shellStore: ObserveAppShellStore?
    private let initialShellStore: ObserveAppShellStore?
    private let storageError: String?
    private let screenRegistry: ObserveShellScreenRegistry
    private let macCoordinator: ObserveMacAppCoordinator?
    private let windowID: UUID
    internal let windowRouteBinding: Binding<ObserveWindowRoute>?

    #if os(macOS)
        @Environment(\.openWindow) private var openWindow
        @Environment(\.openSettings) private var openSettings
    #endif

    /// `true` when durable SwiftData profile storage opened cleanly.
    public var isStorageAvailable: Bool {
        initialShellStore != nil
    }

    /// Human-readable error surfaced when durable SwiftData storage could not be initialized.
    public var storageErrorMessage: String? {
        storageError
    }

    /// Launch route resolved synchronously during initialization before the first render pass.
    public var initialRootRoute: ObserveRootRoute? {
        initialShellStore?.rootRoute
    }

    #if os(iOS)
        public init(
            modelContainer: ModelContainer? = nil,
            credentialStore: any CredentialStore = ObserveKeychainStore(),
            serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
            localDashboardRepositoryProvider: @escaping @MainActor () throws -> any LocalDashboardRepository = {
                try SwiftDataLocalDashboardRepository.openSharedPersistent()
            },
            enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
            cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider(),
            pushNotificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
            remoteNotificationRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
            pushEnvironment: PushEnvironment = .currentBuildDefault,
            pushBridge: ObservePushBridge = ObservePushBridge(),
            userDefaults: UserDefaults = .standard,
            screenRegistry: ObserveShellScreenRegistry = .default,
            persistentContainerProvider: () throws -> ModelContainer = {
                try ObserveModelContainerFactory.makeContainer(inMemory: false)
            }
        ) {
            self.screenRegistry = screenRegistry
            self.macCoordinator = nil
            self.windowID = UUID()
            self.windowRouteBinding = nil

            let resolvedContainer: ModelContainer?
            let openError: String?
            if let modelContainer {
                resolvedContainer = modelContainer
                openError = nil
            } else {
                do {
                    resolvedContainer = try persistentContainerProvider()
                    openError = nil
                } catch {
                    resolvedContainer = nil
                    openError = error.localizedDescription
                }
            }

            if let resolvedContainer {
                let profileStore = ServerProfileStore(
                    modelContainer: resolvedContainer,
                    credentialStore: credentialStore
                )
                let store = ObserveAppShellStore(
                    profileStore: profileStore,
                    serviceSessionFactory: serviceSessionFactory,
                    localDashboardRepositoryProvider: localDashboardRepositoryProvider,
                    enrollmentClientFactory: enrollmentClientFactory,
                    cameraAuthorizationProvider: cameraAuthorizationProvider,
                    pushNotificationCenter: pushNotificationCenter,
                    remoteNotificationRegistrar: remoteNotificationRegistrar,
                    pushEnvironment: pushEnvironment,
                    pushBridge: pushBridge,
                    userDefaults: userDefaults
                )
                self._shellStore = State(wrappedValue: store)
                self.initialShellStore = store
                self.storageError = nil
            } else {
                self._shellStore = State(wrappedValue: nil)
                self.initialShellStore = nil
                self.storageError = openError
            }
        }
    #else
        public init(
            modelContainer: ModelContainer? = nil,
            credentialStore: any CredentialStore = ObserveKeychainStore(),
            serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
            localDashboardRepositoryProvider: @escaping @MainActor () throws -> any LocalDashboardRepository = {
                try SwiftDataLocalDashboardRepository.openSharedPersistent()
            },
            enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
            pushNotificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
            remoteNotificationRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
            pushEnvironment: PushEnvironment = .currentBuildDefault,
            pushBridge: ObservePushBridge = ObservePushBridge(),
            userDefaults: UserDefaults = .standard,
            screenRegistry: ObserveShellScreenRegistry = .default,
            persistentContainerProvider: () throws -> ModelContainer = {
                try ObserveModelContainerFactory.makeContainer(inMemory: false)
            }
        ) {
            self.screenRegistry = screenRegistry
            self.macCoordinator = nil
            self.windowID = UUID()
            self.windowRouteBinding = nil

            let resolvedContainer: ModelContainer?
            let openError: String?
            if let modelContainer {
                resolvedContainer = modelContainer
                openError = nil
            } else {
                do {
                    resolvedContainer = try persistentContainerProvider()
                    openError = nil
                } catch {
                    resolvedContainer = nil
                    openError = error.localizedDescription
                }
            }

            if let resolvedContainer {
                let profileStore = ServerProfileStore(
                    modelContainer: resolvedContainer,
                    credentialStore: credentialStore
                )
                let store = ObserveAppShellStore(
                    profileStore: profileStore,
                    serviceSessionFactory: serviceSessionFactory,
                    localDashboardRepositoryProvider: localDashboardRepositoryProvider,
                    enrollmentClientFactory: enrollmentClientFactory,
                    pushNotificationCenter: pushNotificationCenter,
                    remoteNotificationRegistrar: remoteNotificationRegistrar,
                    pushEnvironment: pushEnvironment,
                    pushBridge: pushBridge,
                    userDefaults: userDefaults
                )
                self._shellStore = State(wrappedValue: store)
                self.initialShellStore = store
                self.storageError = nil
            } else {
                self._shellStore = State(wrappedValue: nil)
                self.initialShellStore = nil
                self.storageError = openError
            }
        }

        /// Multi-window macOS initializer binding a `WindowGroup(for: ObserveWindowRoute.self)` scene
        /// to ``ObserveMacAppCoordinator`` with isolated per-window state and restoration write-back (§4.1).
        public init(
            coordinator: ObserveMacAppCoordinator,
            windowRoute: Binding<ObserveWindowRoute>,
            screenRegistry: ObserveShellScreenRegistry = .default
        ) {
            let id = UUID()
            self.windowID = id
            self.macCoordinator = coordinator
            self.windowRouteBinding = windowRoute
            self.screenRegistry = screenRegistry

            do {
                let store = try coordinator.makeWindowShellStore(
                    windowID: id,
                    route: windowRoute.wrappedValue
                )
                self._shellStore = State(wrappedValue: store)
                self.initialShellStore = store
                self.storageError = nil
            } catch {
                self._shellStore = State(wrappedValue: nil)
                self.initialShellStore = nil
                self.storageError = error.localizedDescription
            }
        }
    #endif

    /// Hosts an externally created ``ObserveAppShellStore`` (useful for previews and tests).
    public init(
        shellStore: ObserveAppShellStore,
        screenRegistry: ObserveShellScreenRegistry = .default,
        macCoordinator: ObserveMacAppCoordinator? = nil,
        windowRoute: Binding<ObserveWindowRoute>? = nil
    ) {
        self._shellStore = State(wrappedValue: shellStore)
        self.initialShellStore = shellStore
        self.storageError = nil
        self.screenRegistry = screenRegistry
        self.macCoordinator = macCoordinator
        self.windowID = UUID()
        self.windowRouteBinding = windowRoute
    }

    public var body: some View {
        rootContent
            #if os(macOS)
                .observeMacWindowActivityMonitor { window in
                    macCoordinator?.attachNSWindow(window, forWindowID: windowID)
                }
                .onAppear {
                    macCoordinator?.registerWindowOpeners(
                        openMainWindow: { route in
                            if let route {
                                openWindow(id: "main", value: route)
                            } else {
                                openWindow(id: "main", value: ObserveWindowRoute.default)
                            }
                        },
                        openSettingsWindow: {
                            openSettings()
                        }
                    )
                    syncRouteFromShellStore()
                }
                .onDisappear {
                    macCoordinator?.unregisterWindow(id: windowID)
                }
                .onChange(of: shellStore?.activeServer?.id) { _, _ in
                    if let shellStore {
                        macCoordinator?.bindEditLock(forWindowID: windowID, shellStore: shellStore)
                    }
                    syncRouteFromShellStore()
                }
                .onChange(of: shellStore?.router.sidebarSelection) { _, _ in
                    syncRouteFromShellStore()
                }
                .onChange(of: shellStore?.serverSessionToken) { _, _ in
                    if let shellStore {
                        macCoordinator?.bindEditLock(forWindowID: windowID, shellStore: shellStore)
                    }
                }
            #endif
            .onOpenURL { url in
                if let macCoordinator {
                    _ = macCoordinator.handleIncomingURL(url)
                } else {
                    _ = shellStore?.handleIncomingURL(url)
                }
            }
    }
}

extension ObserveRootView {
    @ViewBuilder
    private var rootContent: some View {
        if let shellStore {
            switch shellStore.rootRoute {
            case .enrollment(let notice):
                EnrollmentFlowView(
                    store: shellStore.makeEnrollmentStore(),
                    bannerGuidance: notice?.guidance,
                    onCancel: shellStore.canCancelRootEnrollment
                        ? {
                            Task {
                                await shellStore.cancelRootEnrollmentIfPossible()
                            }
                        }
                        : nil,
                    onComplete: { summary in
                        Task {
                            await shellStore.handleEnrollmentCompleted(summary)
                        }
                    }
                )
                .id(shellStore.enrollmentPresentationID)
                #if os(macOS)
                    .navigationTitle("Observe")
                    .focusedSceneValue(
                        \.observeWindowCommandTarget,
                        makeEnrollmentCommandTarget(shellStore: shellStore, notice: notice)
                    )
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
            case .mainShell:
                ObserveMainShellView(
                    shellStore: shellStore,
                    screenRegistry: screenRegistry,
                    macCoordinator: macCoordinator
                )
            }
        } else {
            storageUnavailableView(message: storageError ?? "Unknown storage error.")
        }
    }

    private func storageUnavailableView(message: String) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            Spacer()

            ObserveReenrollmentBanner(
                guidance: ObserveErrorGuidance(
                    kind: .validationFailure,
                    title: "Local storage unavailable",
                    message:
                        "Observe could not open durable local storage for server profiles. "
                        + "Enrolment is disabled until storage is available so credentials are not "
                        + "lost on relaunch.",
                    detail: message,
                    primaryActionTitle: "Retry",
                    requiresReenrollment: false,
                    isRetryable: false
                )
            )

            Spacer()
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
    }
}
