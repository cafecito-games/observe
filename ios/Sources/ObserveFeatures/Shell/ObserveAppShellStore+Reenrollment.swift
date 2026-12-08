// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveAppShellStore {
    /// Handles a revoked device token for `serverID` by removing the revoked profile and Keychain
    /// credentials, invalidating active caches, resetting all five navigation stacks, and routing
    /// to enrolment with a clear revocation explanation.
    public func handleRevokedToken(for serverID: String, reason: String) async {
        let targetProfile = enrolledProfiles.first(where: { $0.id == serverID })
        let wasActive = (activeServer?.id == serverID) || (activeServer == nil)

        try? profileStore.deleteProfile(id: serverID)
        pushCoordinator.handleServerRemoved(serverID: serverID)
        let remainingProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = remainingProfiles
        updateCanCancelRootEnrollment()

        guard wasActive || remainingProfiles.isEmpty else {
            return
        }

        await transitionToEnrollment(
            notice: .tokenRevoked(
                serverName: targetProfile?.displayName,
                serverURL: targetProfile?.baseURL,
                reason: reason
            )
        )
    }

    /// Convenience overload accepting a `UUID` server profile identifier.
    public func handleRevokedToken(for serverID: UUID, reason: String) async {
        await handleRevokedToken(for: serverID.uuidString, reason: reason)
    }

    /// Handles a terminal security or authentication failure (`.fingerprintMismatch` or
    /// `.unauthorized`) surfaced by any feature screen by clearing the affected server and routing
    /// to enrolment with the corresponding explanation banner.
    public func handleReenrollmentRequired(for serverID: String, error: ObserveError) async {
        switch error {
        case .unauthorized(_, let message):
            let reason = message ?? error.localizedDescription
            await handleRevokedToken(for: serverID, reason: reason)
        case .fingerprintMismatch(let expected, let actual):
            let targetProfile = enrolledProfiles.first(where: { $0.id == serverID })
            let wasActive = (activeServer?.id == serverID) || (activeServer == nil)

            try? profileStore.deleteProfile(id: serverID)
            pushCoordinator.handleServerRemoved(serverID: serverID)
            let remainingProfiles = (try? profileStore.fetchSnapshots()) ?? []
            enrolledProfiles = remainingProfiles
            updateCanCancelRootEnrollment()

            guard wasActive || remainingProfiles.isEmpty else {
                return
            }

            await transitionToEnrollment(
                notice: .certificateFingerprintMismatch(
                    serverName: targetProfile?.displayName,
                    serverURL: targetProfile?.baseURL,
                    expected: expected,
                    actual: actual
                )
            )
        default:
            return
        }
    }
}
