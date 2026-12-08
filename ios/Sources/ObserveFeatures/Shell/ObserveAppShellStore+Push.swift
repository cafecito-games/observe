// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveAppShellStore {
    /// Opens the Alert Notifications settings sheet from the shell header menu.
    public func presentNotificationSettings() {
        isPresentingAddServerSheet = false
        pushCoordinator.presentNotificationSettings()
    }

    /// Dismisses the Alert Notifications settings sheet.
    public func dismissNotificationSettings() {
        pushCoordinator.dismissNotificationSettings()
    }

    /// Synchronizes notification authorization and push token registration/clearing whenever
    /// Observe becomes active in the foreground.
    public func handleSceneDidBecomeActive() async {
        await pushCoordinator.refreshAuthorizationAndSync()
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

    /// Navigates directly to Alert Detail for `notification`, switching servers when the payload
    /// identifies another enrolled server, invalidating cached alert state so Alert Detail always
    /// reads live status, and forcing a reload even if that rule is already on screen.
    public func handleNotificationOpen(_ notification: AlertPushNotification) async {
        guard case .mainShell = rootRoute else {
            pendingEnrollmentNotification = notification
            return
        }

        if let targetProfile = matchingProfile(for: notification, in: enrolledProfiles) {
            if targetProfile.id != activeServer?.id {
                await switchServer(to: targetProfile.id)
            }
        }

        guard let activeServices else {
            pendingEnrollmentNotification = notification
            return
        }

        // Push is a wake-up signal only: discard cached GET /v1/alerts snapshots before opening.
        await activeServices.alerts.invalidateCache()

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
        attachPushBridge()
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
                Task {
                    await self.handleReenrollmentRequired(for: serverID, error: error)
                }
            }
        )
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
