// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveAppShellStore {
    /// Opens the Alert Notifications settings sheet from the shell header menu.
    public func presentNotificationSettings() {
        isPresentingAddServerSheet = false
        isPresentingGitHubSettings = false
        pushCoordinator.presentNotificationSettings()
    }

    /// Dismisses the Alert Notifications settings sheet.
    public func dismissNotificationSettings() {
        pushCoordinator.dismissNotificationSettings()
    }

    /// Synchronizes notification authorization, push token registration/clearing, and any pending
    /// multi-server cold-launch notification disambiguation whenever Observe becomes active.
    public func handleSceneDidBecomeActive() async {
        await pushCoordinator.refreshAuthorizationAndSync()
        if let pendingNotification = pendingColdLaunchDisambiguation {
            pendingColdLaunchDisambiguation = nil
            await reconcileColdLaunchServerIfNeeded(for: pendingNotification)
        }
    }

    /// Parses a raw APNs notification `userInfo` payload and navigates to Alert Detail if valid.
    @discardableResult
    public func handleNotificationPayload(_ userInfo: [AnyHashable: Any]) async -> Bool {
        guard let notification = AlertPushPayloadParser.parse(userInfo: userInfo) else {
            return false
        }
        await handleNotificationOpen(notification)
        return true
    }

    /// Navigates directly to Alert Detail for `notification`, resolving the owning server across
    /// all enrolled servers (by explicit payload identity or by live alert state disambiguation
    /// when multiple servers are enrolled), invalidating cached alert state so Alert Detail always
    /// reads live status, and forcing a reload even if that rule is already on screen.
    public func handleNotificationOpen(_ notification: AlertPushNotification) async {
        guard case .mainShell = rootRoute else {
            pendingEnrollmentNotification = notification
            return
        }

        pendingColdLaunchDisambiguation = nil
        notificationOpenGeneration += 1
        let openGeneration = notificationOpenGeneration
        let initialSessionToken = serverSessionToken
        let initialResetGeneration = router.resetGeneration

        let resolvedTarget = await resolveTargetProfile(for: notification)
        guard openGeneration == notificationOpenGeneration,
            serverSessionToken == initialSessionToken,
            router.resetGeneration == initialResetGeneration,
            case .mainShell = rootRoute
        else {
            return
        }

        if let targetProfile = resolvedTarget, targetProfile.id != activeServer?.id {
            await switchServer(to: targetProfile.id)
            guard activeServer?.id == targetProfile.id else {
                return
            }
        }

        guard openGeneration == notificationOpenGeneration else {
            return
        }

        guard let activeServices else {
            pendingEnrollmentNotification = notification
            return
        }

        let postSwitchSessionToken = serverSessionToken
        let postSwitchResetGeneration = router.resetGeneration

        // Push is a wake-up signal only: discard cached GET /v1/alerts snapshots before opening.
        await activeServices.alerts.invalidateCache()

        guard openGeneration == notificationOpenGeneration,
            serverSessionToken == postSwitchSessionToken,
            router.resetGeneration == postSwitchResetGeneration,
            case .mainShell = rootRoute
        else {
            return
        }

        pendingAlertForceRefreshRuleID = notification.ruleID
        pushAlertRefreshRuleID = notification.ruleID
        pushAlertRefreshToken = UUID()
        router.openAlertDetail(
            ruleID: notification.ruleID,
            timeRange: notification.timeRange,
            replacingStack: true
        )
    }

    /// Consumes a one-shot force-refresh marker for `ruleID` when Alert Detail initializes from
    /// a push deep link so its initial load bypasses any cached alert snapshot.
    public func consumePendingAlertForceRefresh(for ruleID: String) -> Bool {
        guard pendingAlertForceRefreshRuleID == ruleID else {
            return false
        }
        pendingAlertForceRefreshRuleID = nil
        return true
    }

    internal func bindPushInfrastructure() {
        bindPushCoordinator()
        if attachesToPushBridge {
            attachPushBridge()
        }
    }

    private func reconcileColdLaunchServerIfNeeded(for notification: AlertPushNotification) async {
        guard case .mainShell = rootRoute, enrolledProfiles.count > 1 else {
            return
        }
        let openGeneration = notificationOpenGeneration
        let initialSessionToken = serverSessionToken
        let initialResetGeneration = router.resetGeneration
        guard let resolvedTarget = await resolveTargetProfile(for: notification) else {
            return
        }
        guard openGeneration == notificationOpenGeneration,
            serverSessionToken == initialSessionToken,
            router.resetGeneration == initialResetGeneration,
            case .mainShell = rootRoute,
            resolvedTarget.id != activeServer?.id
        else {
            return
        }
        await switchServer(to: resolvedTarget.id)
        guard openGeneration == notificationOpenGeneration,
            activeServer?.id == resolvedTarget.id,
            let activeServices
        else {
            return
        }
        let postSwitchSessionToken = serverSessionToken
        let postSwitchResetGeneration = router.resetGeneration
        await activeServices.alerts.invalidateCache()
        guard openGeneration == notificationOpenGeneration,
            serverSessionToken == postSwitchSessionToken,
            router.resetGeneration == postSwitchResetGeneration,
            case .mainShell = rootRoute
        else {
            return
        }
        pendingAlertForceRefreshRuleID = notification.ruleID
        pushAlertRefreshRuleID = notification.ruleID
        pushAlertRefreshToken = UUID()
        router.openAlertDetail(
            ruleID: notification.ruleID,
            timeRange: notification.timeRange,
            replacingStack: true
        )
    }

    private func resolveTargetProfile(
        for notification: AlertPushNotification
    ) async -> ServerProfileSnapshot? {
        if let explicitMatch = matchingProfile(for: notification, in: enrolledProfiles) {
            return explicitMatch
        }
        guard enrolledProfiles.count > 1 else {
            return activeServer
        }

        var bestProfile: ServerProfileSnapshot?
        var bestScore = 0
        let currentActiveID = activeServer?.id

        if let activeServer, let activeServices {
            await activeServices.alerts.invalidateCache()
            if let snapshot = try? await activeServices.alerts.fetchAlerts(
                historyLimit: AlertDetailStore.defaultHistoryLimit
            ) {
                let score = Self.matchScore(for: notification, in: snapshot)
                if score > bestScore {
                    bestScore = score
                    bestProfile = activeServer
                }
            }
        }

        if bestScore >= 3 {
            return bestProfile
        }

        for profile in enrolledProfiles where profile.id != currentActiveID {
            guard let credentials = try? profileStore.loadCredentials(forProfileID: profile.id) else {
                continue
            }
            let probeSession = serviceSessionFactory.makeSession(for: profile, credentials: credentials)
            let snapshot = try? await probeSession.container.alerts.fetchAlerts(
                historyLimit: AlertDetailStore.defaultHistoryLimit
            )
            await probeSession.invalidate()

            if let snapshot {
                let score = Self.matchScore(for: notification, in: snapshot)
                if score > bestScore {
                    bestScore = score
                    bestProfile = profile
                }
            }
        }

        return bestProfile ?? activeServer
    }

    private static func matchScore(
        for notification: AlertPushNotification,
        in snapshot: AlertsSnapshot
    ) -> Int {
        let matchingStates = snapshot.states.filter { $0.ruleID == notification.ruleID }
        let matchingHistory = snapshot.history.filter { $0.ruleID == notification.ruleID }
        guard !matchingStates.isEmpty || !matchingHistory.isEmpty else {
            return 0
        }

        let targetGroup = notification.groupKey
        let hasExactTimestampMatch = Self.hasTimestampMatch(
            notification: notification,
            states: matchingStates,
            history: matchingHistory,
            groupKey: targetGroup
        )
        if hasExactTimestampMatch {
            return 3
        }

        if let targetGroup {
            let groupMatches =
                matchingStates.contains { $0.groupKey == targetGroup }
                || matchingHistory.contains { $0.groupKey == targetGroup }
            if groupMatches {
                return 2
            }
        }
        return 1
    }

    private static func hasTimestampMatch(
        notification: AlertPushNotification,
        states: [AlertState],
        history: [AlertTransition],
        groupKey: String?
    ) -> Bool {
        guard let anchor = notification.firedAt ?? notification.windowTo else {
            return false
        }
        let tolerance: TimeInterval = 5
        let stateMatch = states.contains { state in
            if let groupKey, state.groupKey != groupKey {
                return false
            }
            if let lastNotified = state.lastNotifiedAt, abs(lastNotified.timeIntervalSince(anchor)) <= tolerance {
                return true
            }
            return abs(state.since.timeIntervalSince(anchor)) <= tolerance
        }
        if stateMatch {
            return true
        }
        return history.contains { transition in
            if let groupKey, transition.groupKey != groupKey {
                return false
            }
            return abs(transition.transitionedAt.timeIntervalSince(anchor)) <= tolerance
        }
    }

    private func bindPushCoordinator() {
        pushCoordinator.bind(
            activeServerProvider: { [weak self] in
                guard let self, let activeServer = self.activeServer, let activeServices = self.activeServices else {
                    return nil
                }
                return ActivePushServerTarget(profile: activeServer, services: activeServices)
            },
            enrolledServersProvider: { [weak self] in
                self?.enrolledProfiles ?? []
            },
            transientPushServiceProvider: { [weak self] profile in
                self?.makeTransientPushServiceHandle(for: profile)
            },
            onReenrollmentRequired: { [weak self] serverID, error in
                guard let self else {
                    return
                }
                let taskIdentifier = UUID()
                let task = Task { @MainActor [weak self] in
                    await self?.handleReenrollmentRequired(for: serverID, error: error)
                    self?.reenrollmentTaskBag.remove(id: taskIdentifier)
                }
                self.reenrollmentTaskBag.insert(task, id: taskIdentifier)
            }
        )
    }

    /// Awaits every re-enrollment handler the push coordinator dispatched asynchronously, including
    /// the baseline `GET /v1/projects` authentication probe each handler performs before deciding
    /// whether a profile is genuinely revoked.
    ///
    /// Push registration failures surface through a synchronous callback, so the shell cannot await
    /// the handler inline and instead runs it in an unstructured main-actor task. Callers that need
    /// to observe the outcome await this method rather than relying on how many scheduler turns it
    /// takes.
    internal func awaitPendingReenrollmentHandling() async {
        while true {
            let pending = reenrollmentTaskBag.drain()
            if pending.isEmpty {
                return
            }
            for task in pending {
                await task.value
            }
        }
    }

    private func attachPushBridge() {
        pushBridge.attach(
            onOpenNotification: { [weak self] notification in
                guard let self else {
                    return
                }
                Task {
                    await self.handleNotificationOpen(notification)
                }
            },
            onReceiveDeviceToken: { [weak self] tokenData in
                guard let self else {
                    return
                }
                Task {
                    await self.pushCoordinator.handleDeviceToken(tokenData)
                }
            },
            onFailToRegister: { [weak self] errorDescription in
                self?.pushCoordinator.handleRemoteRegistrationFailure(errorDescription)
            }
        )
    }

    private func makeTransientPushServiceHandle(
        for profile: ServerProfileSnapshot
    ) -> TransientPushServiceHandle? {
        guard let credentials = try? profileStore.loadCredentials(forProfileID: profile.id) else {
            return nil
        }
        let session = serviceSessionFactory.makeSession(for: profile, credentials: credentials)
        return TransientPushServiceHandle(
            service: session.container.push,
            teardown: {
                await session.invalidate()
            }
        )
    }

    internal func matchingProfile(
        for notification: AlertPushNotification,
        in profiles: [ServerProfileSnapshot]
    ) -> ServerProfileSnapshot? {
        if let serverID = notification.serverID {
            if let directMatch = profiles.first(where: { $0.id == serverID || $0.deviceID == serverID }) {
                return directMatch
            }
        }
        if let targetURL = notification.serverURL {
            let normalizedTarget = Self.normalizedServerOrigin(targetURL)
            if let urlMatch = profiles.first(where: { Self.normalizedServerOrigin($0.baseURL) == normalizedTarget }) {
                return urlMatch
            }
        }
        return nil
    }

    private static func normalizedServerOrigin(_ url: URL) -> String {
        let scheme = (url.scheme ?? "https").lowercased()
        let host = (url.host ?? "").lowercased()
        let defaultPort = (scheme == "http") ? 80 : 443
        let port = url.port ?? defaultPort
        return "\(scheme)://\(host):\(port)"
    }
}
