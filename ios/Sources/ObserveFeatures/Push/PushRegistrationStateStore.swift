// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CryptoKit
import Foundation
import ObserveKit

/// Namespaced `UserDefaults` keys used for non-secret push registration metadata.
public enum ObservePushPreferencesKeys: Sendable {
    public static let hasCompletedPermissionPrompt =
        "games.cafecito.platform.observe.push.hasCompletedPermissionPrompt"
    public static let registrationRecords =
        "games.cafecito.platform.observe.push.registrationRecords"
    public static let forcedReregistrationServerIDs =
        "games.cafecito.platform.observe.push.forcedReregistrationServerIDs"
}

/// Non-secret metadata recording the last confirmed APNs registration for a single server profile.
///
/// Stores only a SHA-256 digest of the APNs token (never the raw device token) so token rotation
/// and environment changes are detected reliably without writing sensitive tokens to `UserDefaults`.
public struct PushRegistrationRecord: Codable, Sendable, Hashable {
    public let tokenDigest: String
    public let environment: PushEnvironment
    public let deviceID: String
    public let registeredAt: Date

    public init(
        tokenDigest: String,
        environment: PushEnvironment,
        deviceID: String,
        registeredAt: Date
    ) {
        self.tokenDigest = tokenDigest
        self.environment = environment
        self.deviceID = deviceID
        self.registeredAt = registeredAt
    }
}

/// Computes canonical SHA-256 hex digests for APNs device tokens so rotation checks compare
/// non-secret fingerprints rather than persisting raw APNs tokens in `UserDefaults`.
public enum PushTokenDigest: Sendable {
    public static func sha256Hex(of token: String) -> String {
        let digest = SHA256.hash(data: Data(token.utf8))
        return digest.map { String(format: "%02x", $0) }.joined()
    }
}

/// Persists non-secret push permission prompt state and per-server APNs registration digests
/// in an injectable `UserDefaults` suite.
@MainActor
public final class PushRegistrationStateStore {
    private let userDefaults: UserDefaults
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder

    public init(userDefaults: UserDefaults = .standard) {
        self.userDefaults = userDefaults
        self.encoder = JSONEncoder()
        self.decoder = JSONDecoder()
    }

    public var hasCompletedPermissionPrompt: Bool {
        get {
            userDefaults.bool(forKey: ObservePushPreferencesKeys.hasCompletedPermissionPrompt)
        }
        set {
            userDefaults.set(newValue, forKey: ObservePushPreferencesKeys.hasCompletedPermissionPrompt)
        }
    }

    public func allRecords() -> [String: PushRegistrationRecord] {
        guard
            let data = userDefaults.data(forKey: ObservePushPreferencesKeys.registrationRecords),
            let decoded = try? decoder.decode([String: PushRegistrationRecord].self, from: data)
        else {
            return [:]
        }
        return decoded
    }

    public func record(for serverID: String) -> PushRegistrationRecord? {
        allRecords()[serverID]
    }

    public func saveRecord(_ record: PushRegistrationRecord, for serverID: String) {
        var records = allRecords()
        records[serverID] = record
        persist(records)
    }

    public func removeRecord(for serverID: String) {
        var records = allRecords()
        guard records.removeValue(forKey: serverID) != nil else {
            return
        }
        persist(records)
    }

    public func removeAllRecords() {
        userDefaults.removeObject(forKey: ObservePushPreferencesKeys.registrationRecords)
    }

    public func needsForcedReregistration(for serverID: String) -> Bool {
        forcedReregistrationServerIDs().contains(serverID)
    }

    public func markNeedsForcedReregistration(for serverID: String) {
        var ids = forcedReregistrationServerIDs()
        ids.insert(serverID)
        userDefaults.set(Array(ids).sorted(), forKey: ObservePushPreferencesKeys.forcedReregistrationServerIDs)
    }

    public func clearNeedsForcedReregistration(for serverID: String) {
        var ids = forcedReregistrationServerIDs()
        guard ids.remove(serverID) != nil else {
            return
        }
        userDefaults.set(Array(ids).sorted(), forKey: ObservePushPreferencesKeys.forcedReregistrationServerIDs)
    }

    private func forcedReregistrationServerIDs() -> Set<String> {
        let stored = userDefaults.stringArray(forKey: ObservePushPreferencesKeys.forcedReregistrationServerIDs) ?? []
        return Set(stored)
    }

    private func persist(_ records: [String: PushRegistrationRecord]) {
        guard let encoded = try? encoder.encode(records) else {
            return
        }
        userDefaults.set(encoded, forKey: ObservePushPreferencesKeys.registrationRecords)
    }
}
