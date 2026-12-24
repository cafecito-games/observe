// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Explanation surfaced on the enrolment screen when the app routes back to enrolment because
/// an existing server credential is revoked, missing, or failed certificate pinning.
public enum ObserveEnrollmentNotice: Sendable, Hashable {
    case tokenRevoked(serverName: String?, serverURL: URL?, reason: String)
    case certificateFingerprintMismatch(
        serverName: String?,
        serverURL: URL?,
        expected: String,
        actual: String?
    )
    case credentialsMissing(serverName: String?, serverURL: URL?)

    /// Structured guidance rendered via ``ObserveReenrollmentBanner`` on the enrolment screen.
    public var guidance: ObserveErrorGuidance {
        switch self {
        case .tokenRevoked(let serverName, let serverURL, let reason):
            return Self.tokenRevokedGuidance(serverName: serverName, serverURL: serverURL, reason: reason)
        case .certificateFingerprintMismatch(_, let serverURL, let expected, let actual):
            return ObserveError.fingerprintMismatch(expected: expected, actual: actual)
                .presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
        case .credentialsMissing(let serverName, let serverURL):
            let serverLabel = Self.serverLabel(name: serverName, url: serverURL)
            let targetClause = serverLabel.map { " for \($0)" } ?? ""
            #if os(macOS)
                let reconnectInstruction =
                    "Run 'observe enroll --link' to reconnect this \(ObserveDeviceNoun.current)."
                let actionTitle = "Re-enroll server"
                let title = "Device credentials missing — re-enroll required"
            #else
                let reconnectInstruction =
                    "Scan a fresh QR code from 'observe enroll --qr' to reconnect this device."
                let actionTitle = "Re-enrol server"
                let title = "Device credentials missing — re-enrol required"
            #endif
            return ObserveErrorGuidance(
                kind: .reenrollmentRequired(.tokenUnauthorized),
                title: title,
                message:
                    "Stored credentials\(targetClause) could not be found in Keychain. "
                    + reconnectInstruction,
                detail: nil,
                primaryActionTitle: actionTitle,
                requiresReenrollment: true,
                isRetryable: false
            )
        }
    }

    private static func tokenRevokedGuidance(
        serverName: String?,
        serverURL: URL?,
        reason: String
    ) -> ObserveErrorGuidance {
        let serverLabel = Self.serverLabel(name: serverName, url: serverURL)
        let targetClause = serverLabel.map { " on \($0)" } ?? ""
        let trimmedReason = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        #if os(macOS)
            let title = "Device access revoked — re-enroll required"
            let actionTitle = "Re-enroll server"
            let message =
                "This \(ObserveDeviceNoun.current)'s token was revoked\(targetClause). "
                + "Run 'observe enroll --link' to enroll this \(ObserveDeviceNoun.current) again."
        #else
            let title = "Device access revoked — re-enrol required"
            let actionTitle = "Re-enrol server"
            let message =
                "This device's token was revoked\(targetClause). "
                + "Scan a fresh QR code from 'observe enroll --qr' to enrol this device again."
        #endif
        return ObserveErrorGuidance(
            kind: .reenrollmentRequired(.tokenUnauthorized),
            title: title,
            message: message,
            detail: trimmedReason.isEmpty ? nil : trimmedReason,
            primaryActionTitle: actionTitle,
            requiresReenrollment: true,
            isRetryable: false
        )
    }

    private static func serverLabel(name: String?, url: URL?) -> String? {
        let trimmedName = name?.trimmingCharacters(in: .whitespacesAndNewlines)
        let host = url.map { ObserveServerURLValidator.hostDisplay(for: $0) }
        switch (trimmedName?.isEmpty == false ? trimmedName : nil, host) {
        case (let resolvedName?, let resolvedHost?) where resolvedName != resolvedHost:
            return "\(resolvedName) (\(resolvedHost))"
        case (let resolvedName?, _):
            return resolvedName
        case (nil, let resolvedHost?):
            return resolvedHost
        case (nil, nil):
            return nil
        }
    }
}

/// Top-level route resolved synchronously before rendering the root view hierarchy.
public enum ObserveRootRoute: Sendable, Hashable {
    case enrollment(notice: ObserveEnrollmentNotice?)
    case mainShell(activeServerID: String)
}

/// Dependencies handed from the app shell into each tab root and typed route destination.
@MainActor
public struct ObserveShellContext {
    public let shellStore: ObserveAppShellStore
    public let router: AppRouter
    public let activeServer: ServerProfileSnapshot
    public let services: ObserveServiceContainer
    public let dashboardSession: DashboardSessionController

    public var timeRange: TimeRange {
        shellStore.selectedTimeRange
    }

    public func setTimeRange(_ newTimeRange: TimeRange) {
        shellStore.setSelectedTimeRange(newTimeRange)
    }

    public func handleReenrollmentRequired(for error: ObserveError) {
        Task {
            await shellStore.handleReenrollmentRequired(for: activeServer.id, error: error)
        }
    }
}
