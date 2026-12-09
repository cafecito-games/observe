// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension ObserveAppShellStore {
    /// Removes a locally saved server profile and its credentials, switching to a viable remaining
    /// server when the active profile is removed or returning to enrolment when none remain.
    public func removeServer(id serverID: String) async throws {
        let wasActive = activeServer?.id == serverID

        try profileStore.deleteProfile(id: serverID)
        pushCoordinator.handleServerRemoved(serverID: serverID)

        let remainingProfiles = try profileStore.fetchSnapshots()
        enrolledProfiles = remainingProfiles
        updateCanCancelRootEnrollment()

        guard wasActive else {
            return
        }

        guard let fallback = firstViableProfile(in: remainingProfiles) else {
            await transitionToEnrollment(notice: nil)
            return
        }

        guard let credentials = try profileStore.loadCredentials(forProfileID: fallback.id) else {
            await transitionToEnrollment(notice: nil)
            return
        }

        try profileStore.selectActiveProfile(id: fallback.id)
        let refreshedProfiles = try profileStore.fetchSnapshots()
        let resolvedFallback = refreshedProfiles.first(where: { $0.id == fallback.id }) ?? fallback
        await activateServerSession(
            for: resolvedFallback,
            credentials: credentials,
            profiles: refreshedProfiles
        )
        if let activeServices {
            await pushCoordinator.handleActiveServerChanged(
                profile: resolvedFallback,
                services: activeServices
            )
        }
    }
}
