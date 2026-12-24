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
        onDidModifyProfiles?()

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

    /// Synchronizes `enrolledProfiles` from shared persistence when another macOS window or
    /// Settings adds, removes, or updates a server, preserving this window's active server unless
    /// it was removed or this window was awaiting initial enrollment (§4.1.4).
    public func syncProfilesFromSharedStore() async {
        let latestProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = latestProfiles
        updateCanCancelRootEnrollment()

        if let currentID = activeServer?.id {
            let refreshedCurrent = latestProfiles.first(where: { $0.id == currentID })
            if let refreshedCurrent, (try? profileStore.loadCredentials(forProfileID: currentID)) != nil {
                activeServer = refreshedCurrent
                return
            }
        }

        guard let fallback = firstViableProfile(in: latestProfiles) else {
            if case .mainShell = rootRoute {
                await transitionToEnrollment(notice: nil)
            }
            return
        }

        await switchServer(to: fallback.id)
    }

    /// Reconciles shell state after an interactive dismissal of the modal add-server sheet in case
    /// the user finished enrolling a new server and swiped down instead of tapping the finish button.
    public func syncProfilesAfterAddServerDismissal() async {
        pendingDeepLinkEnrollment = nil
        isPresentingAddServerSheet = false
        let previousIDs = Set(enrolledProfiles.map(\.id))
        await syncProfilesAfterExternalChange()
        let updatedIDs = Set(enrolledProfiles.map(\.id))
        if previousIDs != updatedIDs {
            onDidModifyProfiles?()
        }
    }

    /// Cancels root enrolment when another enrolled server with valid Keychain credentials still
    /// exists (for example after one of multiple enrolled servers was revoked or lost credentials).
    public func cancelRootEnrollmentIfPossible() async {
        pendingDeepLinkEnrollment = nil
        let latestProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = latestProfiles
        updateCanCancelRootEnrollment()
        guard let fallback = firstViableProfile(in: latestProfiles) else {
            return
        }
        await switchServer(to: fallback.id)
    }
}
