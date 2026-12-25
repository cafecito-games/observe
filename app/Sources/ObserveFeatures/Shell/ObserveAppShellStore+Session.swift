// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveAppShellStore {
    internal func resolveInitialLaunchState(
        launchNotification: AlertPushNotification?,
        preferredServerID: String? = nil
    ) {
        let snapshots = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = snapshots
        updateCanCancelRootEnrollment()

        let matchedProfile = launchNotification.flatMap { matchingProfile(for: $0, in: snapshots) }
        let preferredProfile = preferredServerID.flatMap { targetID in
            snapshots.first(where: { $0.id == targetID })
        }
        guard
            let selected = matchedProfile ?? preferredProfile ?? snapshots.first(where: { $0.isActive })
                ?? snapshots.last
        else {
            resetToEnrollmentRoute(notice: nil, deferredNotification: launchNotification)
            return
        }

        guard let credentials = try? profileStore.loadCredentials(forProfileID: selected.id) else {
            resetToEnrollmentRoute(
                notice: .credentialsMissing(
                    serverName: selected.displayName,
                    serverURL: selected.baseURL
                ),
                deferredNotification: launchNotification
            )
            return
        }

        let resolvedSelected = isWindowScoped ? selected : ensureActiveLaunchProfile(selected)
        let session = serviceSessionFactory.makeSession(for: resolvedSelected, credentials: credentials)
        dashboardSession?.dispose()
        activeServer = resolvedSelected
        activeSession = session
        dashboardSession = makeDashboardSession(for: resolvedSelected, services: session.container)
        rootRoute = .mainShell(activeServerID: resolvedSelected.id)

        if let launchNotification {
            applyColdLaunchNotification(
                launchNotification,
                matchedProfile: matchedProfile
            )
        }
    }

    internal func activateServerSession(
        for profile: ServerProfileSnapshot,
        credentials: ServerCredentials,
        profiles: [ServerProfileSnapshot]
    ) async {
        let previousSession = activeSession
        let previousDashboardSession = dashboardSession
        let newSession = serviceSessionFactory.makeSession(for: profile, credentials: credentials)

        previousDashboardSession?.dispose()
        enrolledProfiles = profiles
        activeServer = profile
        activeSession = newSession
        dashboardSession = makeDashboardSession(for: profile, services: newSession.container)
        isPresentingGitHubSettings = false
        filedGitHubLinksByGroupID = [:]
        router.resetAllStacks()
        serverSessionToken = UUID()
        updateCanCancelRootEnrollment()
        rootRoute = .mainShell(activeServerID: profile.id)

        if let previousSession {
            await previousSession.invalidate()
        }
    }

    internal func transitionToEnrollment(notice: ObserveEnrollmentNotice?) async {
        let previousSession = activeSession
        let previousDashboardSession = dashboardSession

        previousDashboardSession?.dispose()
        activeServer = nil
        activeSession = nil
        dashboardSession = nil
        pendingDeepLinkEnrollment = nil
        isPresentingAddServerSheet = false
        isPresentingGitHubSettings = false
        filedGitHubLinksByGroupID = [:]
        router.resetAllStacks()
        serverSessionToken = UUID()
        enrollmentPresentationID = UUID()
        updateCanCancelRootEnrollment()
        rootRoute = .enrollment(notice: notice)

        if let previousSession {
            await previousSession.invalidate()
        }
    }

    internal func makeDashboardSession(
        for profile: ServerProfileSnapshot,
        services: ObserveServiceContainer
    ) -> DashboardSessionController {
        let targetServerID = profile.id
        return DashboardSessionController(
            serverProfileID: profile.id,
            services: services,
            openLocalRepository: localDashboardRepositoryProvider,
            onReenrollmentRequired: { [weak self] error in
                guard let self else {
                    return
                }
                Task {
                    await self.handleReenrollmentRequired(for: targetServerID, error: error)
                }
            }
        )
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

    private func resetToEnrollmentRoute(
        notice: ObserveEnrollmentNotice?,
        deferredNotification: AlertPushNotification?
    ) {
        dashboardSession?.dispose()
        activeServer = nil
        activeSession = nil
        dashboardSession = nil
        pendingEnrollmentNotification = deferredNotification
        rootRoute = .enrollment(notice: notice)
    }

    private func ensureActiveLaunchProfile(_ selected: ServerProfileSnapshot) -> ServerProfileSnapshot {
        guard !selected.isActive else {
            return selected
        }
        try? profileStore.selectActiveProfile(id: selected.id)
        if let refreshed = try? profileStore.fetchSnapshots() {
            enrolledProfiles = refreshed
            return refreshed.first(where: { $0.id == selected.id }) ?? selected
        }
        return selected
    }

    private func applyColdLaunchNotification(
        _ launchNotification: AlertPushNotification,
        matchedProfile: ServerProfileSnapshot?
    ) {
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
