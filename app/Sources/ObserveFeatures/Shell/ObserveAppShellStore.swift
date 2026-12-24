// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` root coordinator owning synchronous launch routing, active server
/// lifecycle, cache invalidation on server switch, token revocation handling, and persisted
/// shell preferences (last-used tab and ``TimeRange``).
@MainActor
@Observable
public final class ObserveAppShellStore {
    public internal(set) var rootRoute: ObserveRootRoute
    public internal(set) var enrolledProfiles: [ServerProfileSnapshot]
    public internal(set) var activeServer: ServerProfileSnapshot?
    public internal(set) var activeSession: ObserveServiceSession?
    public internal(set) var dashboardSession: DashboardSessionController?
    public internal(set) var serverSessionToken: UUID
    public internal(set) var enrollmentPresentationID: UUID
    public internal(set) var pendingDeepLinkEnrollment: PendingEnrollmentDeepLink?
    public private(set) var canCancelRootEnrollment: Bool
    public private(set) var selectedTimeRange: TimeRange
    public var isPresentingAddServerSheet: Bool = false
    public var isPresentingGitHubSettings: Bool = false
    public internal(set) var gitHubSettingsPresentationID: UUID = UUID()
    public internal(set) var issueGitHubLinksRevision: UUID = UUID()
    public internal(set) var filedGitHubLinksByGroupID: [String: [ObserveIssueGitHubLink]] = [:]
    public internal(set) var pushAlertRefreshToken: UUID = UUID()
    public internal(set) var pushAlertRefreshRuleID: String?

    public let router: AppRouter
    public let pushCoordinator: PushNotificationCoordinator

    @ObservationIgnored
    internal let profileStore: ServerProfileStore
    @ObservationIgnored
    internal let serviceSessionFactory: any ObserveServiceSessionFactory
    @ObservationIgnored
    internal let localDashboardRepositoryProvider: @MainActor () throws -> any LocalDashboardRepository
    @ObservationIgnored
    private let enrollmentClientFactory: any EnrollmentClientFactory
    #if os(iOS)
        // Reviewed omission on macOS: camera QR scanning is iOS-only.
        @ObservationIgnored
        private let cameraAuthorizationProvider: any CameraAuthorizationProviding
    #endif
    @ObservationIgnored
    public let gitHubWebAuthSessionPerformer: any GitHubWebAuthSessionPerforming
    @ObservationIgnored
    private let preferencesStore: ObserveShellPreferencesStore
    @ObservationIgnored
    internal let pushBridge: ObservePushBridge
    @ObservationIgnored
    internal var pendingAlertForceRefreshRuleID: String?
    @ObservationIgnored
    internal var pendingEnrollmentNotification: AlertPushNotification?
    @ObservationIgnored
    internal var pendingColdLaunchDisambiguation: AlertPushNotification?
    @ObservationIgnored
    internal var notificationOpenGeneration: Int = 0
    @ObservationIgnored
    internal var activeRevocationProbeServerIDs: Set<String> = []
    @ObservationIgnored
    internal let reenrollmentTaskBag = ReenrollmentTaskBag()
    @ObservationIgnored
    internal let isWindowScoped: Bool
    @ObservationIgnored
    internal let attachesToPushBridge: Bool
    @ObservationIgnored
    internal let onDidModifyProfiles: (@MainActor () -> Void)?

    #if os(iOS)
        public init(
            profileStore: ServerProfileStore,
            serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
            localDashboardRepositoryProvider: @escaping @MainActor () throws -> any LocalDashboardRepository = {
                try SwiftDataLocalDashboardRepository.openSharedPersistent()
            },
            enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
            cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider(),
            gitHubWebAuthSessionPerformer: any GitHubWebAuthSessionPerforming = SystemGitHubWebAuthSessionPerformer(),
            pushNotificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
            remoteNotificationRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
            pushEnvironment: PushEnvironment = .currentBuildDefault,
            pushBridge: ObservePushBridge = ObservePushBridge(),
            userDefaults: UserDefaults = .standard,
            initialServerID: String? = nil,
            initialDestination: ObserveWindowDestination? = nil,
            isWindowScoped: Bool = false,
            attachesToPushBridge: Bool = true,
            onDidModifyProfiles: (@MainActor () -> Void)? = nil
        ) {
            let preferences = ObserveShellPreferencesStore(userDefaults: userDefaults)
            let restoredTab = preferences.loadLastSelectedTab()
            let restoredTimeRange = preferences.loadLastTimeRange()
            let coordinator = PushNotificationCoordinator(
                notificationCenter: pushNotificationCenter,
                remoteRegistrar: remoteNotificationRegistrar,
                userDefaults: userDefaults,
                environment: pushEnvironment
            )

            self.profileStore = profileStore
            self.serviceSessionFactory = serviceSessionFactory
            self.localDashboardRepositoryProvider = localDashboardRepositoryProvider
            self.enrollmentClientFactory = enrollmentClientFactory
            self.cameraAuthorizationProvider = cameraAuthorizationProvider
            self.gitHubWebAuthSessionPerformer = gitHubWebAuthSessionPerformer
            self.preferencesStore = preferences
            self.pushBridge = pushBridge
            self.pushCoordinator = coordinator
            self.isWindowScoped = isWindowScoped
            self.attachesToPushBridge = attachesToPushBridge
            self.onDidModifyProfiles = onDidModifyProfiles
            self.selectedTimeRange = restoredTimeRange
            self.router = Self.makeInitialRouter(
                restoredTab: restoredTab,
                initialDestination: initialDestination
            )
            self.enrolledProfiles = []
            self.activeServer = nil
            self.activeSession = nil
            self.dashboardSession = nil
            self.serverSessionToken = UUID()
            self.enrollmentPresentationID = UUID()
            self.canCancelRootEnrollment = false
            self.rootRoute = .enrollment(notice: nil)

            self.router.setOnTabSelected { [weak preferences] selectedTab in
                preferences?.saveLastSelectedTab(selectedTab)
            }

            // Resolve the launch route and any buffered cold-launch push notification synchronously
            // so the very first render lands directly on Alert Detail with zero flash of Dashboards.
            let launchNotification = attachesToPushBridge ? pushBridge.consumeBufferedLaunchNotification() : nil
            resolveInitialLaunchState(
                launchNotification: launchNotification,
                preferredServerID: initialServerID
            )
            bindPushInfrastructure()
        }
    #else
        public init(
            profileStore: ServerProfileStore,
            serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
            localDashboardRepositoryProvider: @escaping @MainActor () throws -> any LocalDashboardRepository = {
                try SwiftDataLocalDashboardRepository.openSharedPersistent()
            },
            enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
            gitHubWebAuthSessionPerformer: any GitHubWebAuthSessionPerforming = SystemGitHubWebAuthSessionPerformer(),
            pushNotificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
            remoteNotificationRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
            pushEnvironment: PushEnvironment = .currentBuildDefault,
            pushBridge: ObservePushBridge = ObservePushBridge(),
            userDefaults: UserDefaults = .standard,
            initialServerID: String? = nil,
            initialDestination: ObserveWindowDestination? = nil,
            isWindowScoped: Bool = false,
            attachesToPushBridge: Bool = true,
            onDidModifyProfiles: (@MainActor () -> Void)? = nil
        ) {
            let preferences = ObserveShellPreferencesStore(userDefaults: userDefaults)
            let restoredTab = preferences.loadLastSelectedTab()
            let restoredTimeRange = preferences.loadLastTimeRange()
            let coordinator = PushNotificationCoordinator(
                notificationCenter: pushNotificationCenter,
                remoteRegistrar: remoteNotificationRegistrar,
                userDefaults: userDefaults,
                environment: pushEnvironment
            )

            self.profileStore = profileStore
            self.serviceSessionFactory = serviceSessionFactory
            self.localDashboardRepositoryProvider = localDashboardRepositoryProvider
            self.enrollmentClientFactory = enrollmentClientFactory
            self.gitHubWebAuthSessionPerformer = gitHubWebAuthSessionPerformer
            self.preferencesStore = preferences
            self.pushBridge = pushBridge
            self.pushCoordinator = coordinator
            self.isWindowScoped = isWindowScoped
            self.attachesToPushBridge = attachesToPushBridge
            self.onDidModifyProfiles = onDidModifyProfiles
            self.selectedTimeRange = restoredTimeRange
            self.router = Self.makeInitialRouter(
                restoredTab: restoredTab,
                initialDestination: initialDestination
            )
            self.enrolledProfiles = []
            self.activeServer = nil
            self.activeSession = nil
            self.dashboardSession = nil
            self.serverSessionToken = UUID()
            self.enrollmentPresentationID = UUID()
            self.canCancelRootEnrollment = false
            self.rootRoute = .enrollment(notice: nil)

            self.router.setOnTabSelected { [weak preferences] selectedTab in
                preferences?.saveLastSelectedTab(selectedTab)
            }

            // Resolve the launch route and any buffered cold-launch push notification synchronously
            // so the very first render lands directly on Alert Detail with zero flash of Dashboards.
            let launchNotification = attachesToPushBridge ? pushBridge.consumeBufferedLaunchNotification() : nil
            resolveInitialLaunchState(
                launchNotification: launchNotification,
                preferredServerID: initialServerID
            )
            bindPushInfrastructure()
        }
    #endif

    private static func makeInitialRouter(
        restoredTab: ObserveTab,
        initialDestination: ObserveWindowDestination?
    ) -> AppRouter {
        guard let initialDestination else {
            return AppRouter(selectedTab: restoredTab)
        }
        switch initialDestination {
        case .dashboard(let boardID):
            return AppRouter(selectedTab: .dashboards, selectedDashboardID: boardID)
        case .explore(let tab):
            return AppRouter(selectedTab: tab)
        }
    }

    /// Service container bound to the currently active server profile, if enrolled and authenticated.
    public var activeServices: ObserveServiceContainer? {
        activeSession?.container
    }

    /// Active notice when routed to enrolment because of revocation, pinning mismatch, or missing credentials.
    public var enrollmentNotice: ObserveEnrollmentNotice? {
        if case .enrollment(let notice) = rootRoute {
            return notice
        }
        return nil
    }

    /// Updates the global query ``TimeRange`` and persists it in `UserDefaults`.
    public func setSelectedTimeRange(_ timeRange: TimeRange) {
        selectedTimeRange = timeRange
        preferencesStore.saveLastTimeRange(timeRange)
    }

    /// Opens the modal enrolment sheet to add an additional server from the server switcher.
    public func presentAddServerSheet() {
        pendingDeepLinkEnrollment = nil
        isPresentingGitHubSettings = false
        enrollmentPresentationID = UUID()
        isPresentingAddServerSheet = true
    }

    /// Dismisses the modal add-server enrolment sheet.
    public func dismissAddServerSheet() {
        pendingDeepLinkEnrollment = nil
        isPresentingAddServerSheet = false
    }

    /// Creates a fresh ``EnrollmentStore`` wired to this shell's factories and profile persistence.
    public func makeEnrollmentStore() -> EnrollmentStore {
        #if os(iOS)
            return EnrollmentStore(
                enrollmentClientFactory: enrollmentClientFactory,
                profileStore: profileStore,
                cameraAuthorizationProvider: cameraAuthorizationProvider,
                initialDeepLink: pendingDeepLinkEnrollment
            )
        #else
            return EnrollmentStore(
                enrollmentClientFactory: enrollmentClientFactory,
                profileStore: profileStore,
                initialDeepLink: pendingDeepLinkEnrollment
            )
        #endif
    }

    /// Builds the dependency context passed into each tab root and typed route destination.
    public func makeShellContext() -> ObserveShellContext? {
        guard let activeServer, let services = activeServices, let dashboardSession else {
            return nil
        }
        return ObserveShellContext(
            shellStore: self,
            router: router,
            activeServer: activeServer,
            services: services,
            dashboardSession: dashboardSession
        )
    }
}

extension ObserveAppShellStore {
    /// Switches the active server to `profileID`, updating persisted selection, building a fresh
    /// service container for that server's credentials, resetting all five navigation stacks, and
    /// invalidating all caches on the outgoing server's service container.
    public func switchServer(to profileID: String) async {
        let latestProfiles = (try? profileStore.fetchSnapshots()) ?? enrolledProfiles
        enrolledProfiles = latestProfiles

        guard let targetProfile = latestProfiles.first(where: { $0.id == profileID }) else {
            return
        }
        if isCurrentlyActiveMainShell(for: targetProfile.id) {
            return
        }

        let loadedCredentials = try? profileStore.loadCredentials(forProfileID: targetProfile.id)
        guard let credentials = loadedCredentials else {
            await transitionToEnrollment(
                notice: .credentialsMissing(
                    serverName: targetProfile.displayName,
                    serverURL: targetProfile.baseURL
                )
            )
            return
        }

        if !isWindowScoped {
            do {
                try profileStore.selectActiveProfile(id: targetProfile.id)
            } catch {
                return
            }
        }

        let refreshedProfiles = (try? profileStore.fetchSnapshots()) ?? latestProfiles
        let resolvedProfile = refreshedProfiles.first(where: { $0.id == targetProfile.id }) ?? targetProfile
        await activateServerSession(
            for: resolvedProfile,
            credentials: credentials,
            profiles: refreshedProfiles
        )
        if let activeServices {
            await pushCoordinator.handleActiveServerChanged(
                profile: resolvedProfile,
                services: activeServices
            )
        }
    }

    /// Completes initial enrolment or modal add-server enrolment, switching cleanly into the five-tab
    /// shell bound to the newly enrolled server.
    public func handleEnrollmentCompleted(_ summary: EnrolledServerSummary) async {
        pendingDeepLinkEnrollment = nil
        isPresentingAddServerSheet = false
        let refreshedProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = refreshedProfiles

        guard let targetProfile = refreshedProfiles.first(where: { $0.id == summary.profileID }) else {
            await syncProfilesAfterExternalChange()
            onDidModifyProfiles?()
            return
        }

        guard let credentials = try? profileStore.loadCredentials(forProfileID: targetProfile.id) else {
            await transitionToEnrollment(
                notice: .credentialsMissing(
                    serverName: targetProfile.displayName,
                    serverURL: targetProfile.baseURL
                )
            )
            onDidModifyProfiles?()
            return
        }

        try? profileStore.selectActiveProfile(id: targetProfile.id)
        let syncedProfiles = (try? profileStore.fetchSnapshots()) ?? refreshedProfiles
        let resolvedProfile = syncedProfiles.first(where: { $0.id == targetProfile.id }) ?? targetProfile
        await activateServerSession(
            for: resolvedProfile,
            credentials: credentials,
            profiles: syncedProfiles
        )
        onDidModifyProfiles?()
        if let activeServices {
            await pushCoordinator.handleEnrollmentCompleted(
                profile: resolvedProfile,
                services: activeServices
            )
        }
        if let deferredNotification = pendingEnrollmentNotification {
            pendingEnrollmentNotification = nil
            await handleNotificationOpen(deferredNotification)
        }
    }

    internal func updateCanCancelRootEnrollment() {
        canCancelRootEnrollment = (firstViableProfile(in: enrolledProfiles) != nil)
    }
}
