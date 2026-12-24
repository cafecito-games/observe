// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Capability grant assigned to an enrolled Observe iOS device token.
public enum DeviceGrant: Sendable, Hashable, Codable {
    /// Allows querying telemetry (metrics, logs, issues, events, traces, sessions, alerts).
    case query
    /// Allows updating issue status (resolve, ignore, reopen).
    case issueStatus
    /// Allows registering an APNs push token and receiving alert notifications.
    case alertPush
    /// Allows creating and updating alert rules.
    case alertRules
    /// Forward-compatible representation for future server-defined grants.
    case custom(String)

    /// Known standard device grants supported by Observe servers.
    public static let knownGrants: [DeviceGrant] = [
        .query,
        .issueStatus,
        .alertPush,
        .alertRules,
    ]

    public init(wireValue: String) throws {
        let trimmed = wireValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw MappingError(
                typeName: "DeviceGrant",
                field: "grants",
                reason: "grant entry must not be empty"
            )
        }
        switch trimmed.lowercased() {
        case "query":
            self = .query
        case "issue-status":
            self = .issueStatus
        case "alert-push":
            self = .alertPush
        case "alert-rules":
            self = .alertRules
        default:
            self = .custom(trimmed)
        }
    }

    /// Canonical wire string for this grant.
    public var rawValue: String {
        switch self {
        case .query:
            return "query"
        case .issueStatus:
            return "issue-status"
        case .alertPush:
            return "alert-push"
        case .alertRules:
            return "alert-rules"
        case .custom(let value):
            return value
        }
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let rawValue = try container.decode(String.self)
        try self.init(wireValue: rawValue)
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

/// Redeemed enrollment credential returned once by `POST /v1/enroll/claim`.
///
/// The full bearer `token` is intentionally redacted from `description` and `debugDescription`
/// so accidental logging never leaks credentials.
public struct EnrollmentClaim: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible {
    public let deviceID: String
    public let displayName: String
    public let token: String
    public let grants: [DeviceGrant]
    public let createdAt: Date

    /// Safe non-secret prefix suitable for confirmation screens without displaying the full token.
    public var tokenPrefix: String {
        guard token.count >= 12 else {
            return "***"
        }
        return "\(token.prefix(8))..."
    }

    public var description: String {
        let grantValues = grants.map(\.rawValue)
        return
            "EnrollmentClaim(deviceID: \(deviceID), displayName: \(displayName), "
            + "token: \(tokenPrefix), grants: \(grantValues))"
    }

    public var debugDescription: String {
        description
    }

    public init(
        deviceID: String,
        displayName: String,
        token: String,
        grants: [DeviceGrant],
        createdAt: Date
    ) {
        self.deviceID = deviceID
        self.displayName = displayName
        self.token = token
        self.grants = grants
        self.createdAt = createdAt
    }
}

/// Enrolled client device metadata returned by Observe's device endpoints.
public struct EnrolledDevice: Sendable, Hashable, Identifiable {
    public let id: String
    public let displayName: String
    public let grants: [DeviceGrant]
    public let createdAt: Date
    public let lastSeenAt: Date?
    public let revokedAt: Date?

    public var isRevoked: Bool {
        revokedAt != nil
    }

    public init(
        id: String,
        displayName: String,
        grants: [DeviceGrant],
        createdAt: Date,
        lastSeenAt: Date? = nil,
        revokedAt: Date? = nil
    ) {
        self.id = id
        self.displayName = displayName
        self.grants = grants
        self.createdAt = createdAt
        self.lastSeenAt = lastSeenAt
        self.revokedAt = revokedAt
    }
}
