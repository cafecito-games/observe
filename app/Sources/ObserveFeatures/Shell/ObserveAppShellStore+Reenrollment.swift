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
        onDidModifyProfiles?()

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

    /// Handles a terminal security or authentication failure (`.fingerprintMismatch` or HTTP `401`
    /// `.unauthorized`) surfaced by any feature screen by clearing the affected server and routing
    /// to enrolment with the corresponding explanation banner.
    ///
    /// HTTP `403 Forbidden` (missing grant or endpoint permission) is intentionally ignored here so
    /// an endpoint permission failure never deletes a working server profile or claims the device
    /// was revoked.
    ///
    /// For HTTP `401 Unauthorized`, the shell verifies the token against the baseline
    /// `GET /v1/projects` endpoint (bypassing caches) before deleting the profile. Older Observe
    /// servers return `401` rather than `404` when an enrolled device hits an endpoint introduced in
    /// a newer release, and device-only routes such as `POST /v1/devices/push` return `401` for
    /// manually configured static query tokens; verifying against `GET /v1/projects` prevents a
    /// working profile from being falsely wiped as revoked.
    public func handleReenrollmentRequired(for serverID: String, error: ObserveError) async {
        switch error {
        case .unauthorized(let statusCode, let message) where statusCode == 401:
            await handleUnauthorizedReenrollment(
                for: serverID,
                reason: message ?? error.localizedDescription
            )
        case .fingerprintMismatch(let expected, let actual):
            await handleFingerprintMismatch(
                for: serverID,
                expected: expected,
                actual: actual
            )
        default:
            return
        }
    }

    private func handleUnauthorizedReenrollment(for serverID: String, reason: String) async {
        let isActiveServer = activeServer?.id == serverID
        guard isActiveServer || enrolledProfiles.contains(where: { $0.id == serverID }) else {
            return
        }
        guard activeRevocationProbeServerIDs.insert(serverID).inserted else {
            return
        }
        defer {
            activeRevocationProbeServerIDs.remove(serverID)
        }

        let capturedSessionToken = serverSessionToken
        let verificationResult = await verifyServerTokenStatus(
            for: serverID,
            isActiveServer: isActiveServer
        )

        if isActiveServer {
            guard activeServer?.id == serverID, serverSessionToken == capturedSessionToken else {
                return
            }
        } else {
            guard enrolledProfiles.contains(where: { $0.id == serverID }) else {
                return
            }
        }

        switch verificationResult {
        case .confirmedRevoked:
            await handleRevokedToken(for: serverID, reason: reason)
        case .fingerprintMismatch(let expected, let actual):
            await handleFingerprintMismatch(for: serverID, expected: expected, actual: actual)
        case .stillValid,
            .inconclusive:
            return
        }
    }

    private func handleFingerprintMismatch(
        for serverID: String,
        expected: String,
        actual: String?
    ) async {
        guard activeServer?.id == serverID || enrolledProfiles.contains(where: { $0.id == serverID }) else {
            return
        }
        let targetProfile = enrolledProfiles.first(where: { $0.id == serverID })
        let wasActive = (activeServer?.id == serverID) || (activeServer == nil)

        try? profileStore.deleteProfile(id: serverID)
        pushCoordinator.handleServerRemoved(serverID: serverID)
        let remainingProfiles = (try? profileStore.fetchSnapshots()) ?? []
        enrolledProfiles = remainingProfiles
        updateCanCancelRootEnrollment()
        onDidModifyProfiles?()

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
    }

    private func verifyServerTokenStatus(
        for serverID: String,
        isActiveServer: Bool
    ) async -> TokenVerificationOutcome {
        if isActiveServer, let activeServices {
            return await probeBaselineAuth(using: activeServices.system)
        }

        guard let targetProfile = enrolledProfiles.first(where: { $0.id == serverID }),
            let credentials = try? profileStore.loadCredentials(forProfileID: serverID)
        else {
            return .inconclusive
        }

        let probeSession = serviceSessionFactory.makeSession(for: targetProfile, credentials: credentials)
        let outcome = await probeBaselineAuth(using: probeSession.container.system)
        await probeSession.invalidate()
        return outcome
    }

    private func probeBaselineAuth(using systemService: any SystemService) async -> TokenVerificationOutcome {
        await systemService.invalidateCache()
        do {
            _ = try await systemService.fetchProjects()
            return .stillValid
        } catch {
            let observeError = Self.classifyVerificationError(error)
            switch observeError {
            case .unauthorized(let statusCode, _) where statusCode == 401:
                return .confirmedRevoked
            case .fingerprintMismatch(let expected, let actual):
                return .fingerprintMismatch(expected: expected, actual: actual)
            default:
                return .inconclusive
            }
        }
    }

    private static func classifyVerificationError(_ error: any Error) -> ObserveError {
        if let typed = error as? ObserveError {
            return typed
        }
        if error is CancellationError {
            return .cancelled
        }
        return .transport(message: error.localizedDescription)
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
}

private enum TokenVerificationOutcome: Sendable, Equatable {
    case stillValid
    case confirmedRevoked
    case fingerprintMismatch(expected: String, actual: String?)
    case inconclusive
}
