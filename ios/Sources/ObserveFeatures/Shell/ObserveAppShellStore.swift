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
    public internal(set) var serverSessionToken: UUID
    public internal(set) var enrollmentPresentationID: UUID
    public private(set) var canCancelRootEnrollment: Bool
    public private(set) var selectedTimeRange: TimeRange
    public var isPresentingAddServerSheet: Bool = false
    public var isPresentingGitHubSettings: Bool = false
    public internal(set) var gitHubSettingsPresentationID: UUID = UUID()
    public internal(set) var pushAlertRefreshToken: UUID = UUID()
    public internal(set) var pushAlertRefreshRuleID: String?

    public let router: AppRouter
    public let pushCoordinator: PushNotificationCoordinator

    @ObservationIgnored
    internal let profileStore: ServerProfileStore
    @ObservationIgnored
    internal let serviceSessionFactory: any ObserveServiceSessionFactory
    @ObservationIgnored
    private let enrollmentClientFactory: any EnrollmentClientFactory
    @ObservationIgnored
    private let cameraAuthorizationProvider: any CameraAuthorizationProviding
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

    public init(
        profileStore: ServerProfileStore,
        serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
        enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
        cameraAuthorizationProvider: any CameraAuthorizationProviding = SystemCameraAuthorizationProvider(),
        gitHubWebAuthSessionPerformer: any GitHubWebAuthSessionPerforming = SystemGitHubWebAuthSessionPerformer(),
        pushNotificationCenter: any PushNotificationCenterProviding = SystemPushNotificationCenterProvider(),
        remoteNotificationRegistrar: any RemoteNotificationRegistering = SystemRemoteNotificationRegistrar(),
        pushEnvironment: PushEnvironment = .currentBuildDefault,
        pushBridge: ObservePushBridge = ObservePushBridge(),
        userDefaults: UserDefaults = .standard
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
        self.enrollmentClientFactory = enrollmentClientFactory
        self.cameraAuthorizationProvider = cameraAuthorizationProvider
        self.gitHubWebAuthSessionPerformer = gitHubWebAuthSessionPerformer
        self.preferencesStore = preferences
        self.pushBridge = pushBridge
        self.pushCoordinator = coordinator
        self.selectedTimeRange = restoredTimeRange
        self.router = AppRouter(selectedTab: restoredTab)
        self.enrolledProfiles = []
        self.activeServer = nil
        self.activeSession = nil
        self.serverSessionToken = UUID()
        self.enrollmentPresentationID = UUID()
        self.canCancelRootEnrollment = false
        self.rootRoute = .enrollment(notice: nil)

        self.router.setOnTabSelected { [weak preferences] selectedTab in
            preferences?.saveLastSelectedTab(selectedTab)
        }

        // Resolve the launch route and any buffered cold-launch push notification synchronously
        // so the very first render lands directly on Alert Detail with zero flash of Now.
        let launchNotification = pushBridge.consumeBufferedLaunchNotification()
        resolveInitialLaunchState(launchNotification: launchNotification)
        bindPushInfrastructure()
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
        isPresentingGitHubSettings = false
        enrollmentPresentationID = UUID()
        isPresentingAddServerSheet = true
    }

    /// Dismisses the modal add-server enrolment sheet.
    public func dismissAddServerSheet() {
        isPresentingAddServerSheet = false
    }

    /// Creates a fresh ``EnrollmentStore`` wired to this shell's factories and profile persistence.
    public func makeEnrollmentStore() -> EnrollmentStore {
        EnrollmentStore(
            enrollmentClientFactory: enrollmentClientFactory,
            profileStore: profileStore,
            cameraAuthorizationProvider: cameraAuthorizationProvider
        )
    }

    /// Builds the dependency context passed into each tab root and typed route destination.
    public func makeShellContext() -> ObserveShellContext? {
        guard let activeServer, let services = activeServices else {
            return nil
        }
        return ObserveShellContext(
            shellStore: self,
            router: router,
            activeServer: activeServer,
            services: services
        )
    }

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

        do {
            try profileStore.selectActiveProfile(id: targetProfile.id)
        } catch {
            return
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
        isPresentingAddServerSheet = false
        let refreshedProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = refreshedProfiles

        guard let targetProfile = refreshedProfiles.first(where: { $0.id == summary.profileID }) else {
            await syncProfilesAfterExternalChange()
            return
        }

        guard let credentials = try? profileStore.loadCredentials(forProfileID: targetProfile.id) else {
            await transitionToEnrollment(
                notice: .credentialsMissing(
                    serverName: targetProfile.displayName,
                    serverURL: targetProfile.baseURL
                )
            )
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

    /// Reconciles shell state after an interactive dismissal of the modal add-server sheet in case
    /// the user finished enrolling a new server and swiped down instead of tapping the finish button.
    public func syncProfilesAfterAddServerDismissal() async {
        isPresentingAddServerSheet = false
        await syncProfilesAfterExternalChange()
    }

    /// Cancels root enrolment when another enrolled server with valid Keychain credentials still
    /// exists (for example after one of multiple enrolled servers was revoked or lost credentials).
    public func cancelRootEnrollmentIfPossible() async {
        let latestProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = latestProfiles
        updateCanCancelRootEnrollment()
        guard let fallback = firstViableProfile(in: latestProfiles) else {
            return
        }
        await switchServer(to: fallback.id)
    }

    internal func updateCanCancelRootEnrollment() {
        canCancelRootEnrollment = (firstViableProfile(in: enrolledProfiles) != nil)
    }

    internal func transitionToEnrollment(notice: ObserveEnrollmentNotice?) async {
        let previousSession = activeSession

        activeServer = nil
        activeSession = nil
        isPresentingAddServerSheet = false
        isPresentingGitHubSettings = false
        router.resetAllStacks()
        serverSessionToken = UUID()
        enrollmentPresentationID = UUID()
        updateCanCancelRootEnrollment()
        rootRoute = .enrollment(notice: notice)

        if let previousSession {
            await previousSession.invalidate()
        }
    }
}

extension ObserveAppShellStore {
    internal func resolveInitialLaunchState(launchNotification: AlertPushNotification?) {
        let snapshots = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = snapshots
        updateCanCancelRootEnrollment()

        let matchedProfile = launchNotification.flatMap { matchingProfile(for: $0, in: snapshots) }
        guard let selected = matchedProfile ?? snapshots.first(where: { $0.isActive }) ?? snapshots.last else {
            activeServer = nil
            activeSession = nil
            pendingEnrollmentNotification = launchNotification
            rootRoute = .enrollment(notice: nil)
            return
        }

        guard let credentials = try? profileStore.loadCredentials(forProfileID: selected.id) else {
            activeServer = nil
            activeSession = nil
            pendingEnrollmentNotification = launchNotification
            rootRoute = .enrollment(
                notice: .credentialsMissing(
                    serverName: selected.displayName,
                    serverURL: selected.baseURL
                )
            )
            return
        }

        var resolvedSelected = selected
        if !selected.isActive {
            try? profileStore.selectActiveProfile(id: selected.id)
            if let refreshed = try? profileStore.fetchSnapshots() {
                enrolledProfiles = refreshed
                resolvedSelected = refreshed.first(where: { $0.id == selected.id }) ?? selected
            }
        }

        let session = serviceSessionFactory.makeSession(for: resolvedSelected, credentials: credentials)
        activeServer = resolvedSelected
        activeSession = session
        rootRoute = .mainShell(activeServerID: resolvedSelected.id)

        if let launchNotification {
            pendingAlertForceRefreshRuleID = launchNotification.ruleID
            pushAlertRefreshRuleID = launchNotification.ruleID
            if enrolledProfiles.count > 1 && matchedProfile == nil {
                pendingColdLaunchDisambiguation = launchNotification
            }
            router.openAlertDetail(
                ruleID: launchNotification.ruleID,
                timeRange: launchNotification.timeRange,
                replacingStack: true
            )
        }
    }

    internal func activateServerSession(
        for profile: ServerProfileSnapshot,
        credentials: ServerCredentials,
        profiles: [ServerProfileSnapshot]
    ) async {
        let previousSession = activeSession
        let newSession = serviceSessionFactory.makeSession(for: profile, credentials: credentials)

        enrolledProfiles = profiles
        activeServer = profile
        activeSession = newSession
        isPresentingGitHubSettings = false
        router.resetAllStacks()
        serverSessionToken = UUID()
        updateCanCancelRootEnrollment()
        rootRoute = .mainShell(activeServerID: profile.id)

        if let previousSession {
            await previousSession.invalidate()
        }
    }

    internal func firstViableProfile(in profiles: [ServerProfileSnapshot]) -> ServerProfileSnapshot? {
        let viableProfiles = profiles.filter { profile in
            (try? profileStore.loadCredentials(forProfileID: profile.id)) != nil
        }
        return viableProfiles.first(where: { $0.isActive }) ?? viableProfiles.last
    }

    internal func syncProfilesAfterExternalChange() async {
        let latestProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = latestProfiles

        guard let desiredActive = latestProfiles.first(where: { $0.isActive }) ?? latestProfiles.last else {
            if case .mainShell = rootRoute {
                await transitionToEnrollment(notice: nil)
            }
            return
        }

        if isCurrentlyActiveMainShell(for: desiredActive.id) {
            return
        }

        await switchServer(to: desiredActive.id)
    }

    internal func isCurrentlyActiveMainShell(for serverID: String) -> Bool {
        guard activeServer?.id == serverID, activeSession != nil else {
            return false
        }
        if case .mainShell(let currentID) = rootRoute {
            return currentID == serverID
        }
        return false
    }
}
