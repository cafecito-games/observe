// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Active step inside the enrolment workflow.
public enum EnrollmentStep: Sendable, Equatable {
    case scanner
    case linkConfirmation
    case manualEntry
    case confirmed(EnrolledServerSummary)
}

/// Parsed outcome of an incoming `observe://enroll?...` deep link awaiting explicit user
/// confirmation (or error dismissal).
///
/// Structurally redacts single-use claim codes from `description` and `debugDescription`.
public enum PendingEnrollmentDeepLink: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible {
    case payload(EnrollmentQRPayload)
    case invalid(EnrollmentQRPayloadError)

    /// Returns `true` when `url` targets the `observe://enroll` deep-link route, leaving
    /// `observe://github/callback` and unrelated URLs untouched.
    public static func isEnrollmentURL(_ url: URL) -> Bool {
        url.scheme?.lowercased() == "observe" && url.host?.lowercased() == "enroll"
    }

    /// Parses `url` when it targets `observe://enroll`; returns `nil` for unrelated URLs.
    public static func parse(url: URL) -> PendingEnrollmentDeepLink? {
        guard isEnrollmentURL(url) else {
            return nil
        }
        do {
            return .payload(try EnrollmentQRPayload.parse(url.absoluteString))
        } catch let error as EnrollmentQRPayloadError {
            return .invalid(error)
        } catch {
            return .invalid(.malformedPayload(reason: error.localizedDescription))
        }
    }

    public var description: String {
        switch self {
        case .payload(let payload):
            return "PendingEnrollmentDeepLink.payload(\(payload.description))"
        case .invalid(let error):
            return "PendingEnrollmentDeepLink.invalid(\(error))"
        }
    }

    public var debugDescription: String {
        description
    }
}

/// Human-readable capability rows displayed on the enrolment confirmation screen.
public enum EnrollmentCapabilities: Sendable {
    /// Explicit actions an enrolled mobile device is NOT permitted to perform.
    public static let deniedCapabilities: [String] = [
        "Manage server administration or ingest config"
    ]

    /// Maps a granted ``DeviceGrant`` to its user-facing description matching the mockups.
    public static func description(for grant: DeviceGrant) -> String {
        switch grant {
        case .query:
            return "Query metrics, logs, traces and sessions"
        case .issueStatus:
            return "Resolve and ignore issues"
        case .alertPush:
            return "Receive alert pushes for firing rules"
        case .alertRules:
            return "Create and update alert rules"
        case .custom(let rawValue):
            return "Custom access: \(rawValue)"
        }
    }
}

/// Non-secret confirmation state displayed after a server is enrolled.
///
/// Structurally omits the raw bearer token — only ``tokenPrefix`` is ever held in UI state.
public struct EnrolledServerSummary: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible {
    public let profileID: String
    public let serverName: String
    public let serverURL: URL
    public let deviceID: String
    public let deviceDisplayName: String
    public let tokenPrefix: String
    public let pinnedFingerprint: CertificateFingerprint?
    public let grants: [DeviceGrant]
    public let createdAt: Date
    public let expiresAt: Date?
    public let isManualEntry: Bool
    public let projects: [String]

    public var hostDisplay: String {
        ObserveServerURLValidator.hostDisplay(for: serverURL)
    }

    public var allowedCapabilityDescriptions: [String] {
        grants.map(EnrollmentCapabilities.description(for:))
    }

    public var deniedCapabilityDescriptions: [String] {
        var capabilities = EnrollmentCapabilities.deniedCapabilities
        if !grants.contains(.alertRules) {
            capabilities.append("Create and update alert rules")
        }
        return capabilities
    }

    public var description: String {
        let fingerprintSummary = pinnedFingerprint?.shortDisplay ?? "unpinned"
        let grantValues = grants.map(\.rawValue)
        return
            "EnrolledServerSummary(profileID: \(profileID), serverName: \(serverName), "
            + "serverURL: \(serverURL.absoluteString), deviceID: \(deviceID), "
            + "tokenPrefix: \(tokenPrefix), pinnedFingerprint: \(fingerprintSummary), "
            + "grants: \(grantValues))"
    }

    public var debugDescription: String {
        description
    }

    public init(
        profileID: String,
        serverName: String,
        serverURL: URL,
        deviceID: String,
        deviceDisplayName: String,
        tokenPrefix: String,
        pinnedFingerprint: CertificateFingerprint?,
        grants: [DeviceGrant],
        createdAt: Date,
        expiresAt: Date?,
        isManualEntry: Bool,
        projects: [String] = []
    ) {
        self.profileID = profileID
        self.serverName = serverName
        self.serverURL = serverURL
        self.deviceID = deviceID
        self.deviceDisplayName = deviceDisplayName
        self.tokenPrefix = tokenPrefix
        self.pinnedFingerprint = pinnedFingerprint
        self.grants = grants
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.isManualEntry = isManualEntry
        self.projects = projects
    }
}
