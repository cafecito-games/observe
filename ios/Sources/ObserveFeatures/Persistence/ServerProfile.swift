// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Persisted non-secret metadata for an enrolled Observe server.
///
/// Bearer tokens and authoritative pinned certificate fingerprints live exclusively in the
/// Keychain (`CredentialStore`), keyed by ``id``. This model stores only the safe display
/// ``tokenPrefix`` and non-secret connection metadata.
@Model
public final class ServerProfile {
    @Attribute(.unique) public var id: String
    public var displayName: String
    public var baseURLString: String
    public var deviceID: String
    public var deviceDisplayName: String
    public var tokenPrefix: String
    public var pinnedFingerprintCanonical: String?
    public var grantRawValues: [String]
    public var createdAt: Date
    public var expiresAt: Date?
    public var isActive: Bool

    public init(
        id: String = UUID().uuidString,
        displayName: String,
        baseURLString: String,
        deviceID: String,
        deviceDisplayName: String,
        tokenPrefix: String,
        pinnedFingerprintCanonical: String?,
        grantRawValues: [String],
        createdAt: Date,
        expiresAt: Date? = nil,
        isActive: Bool = true
    ) {
        self.id = id
        self.displayName = displayName
        self.baseURLString = baseURLString
        self.deviceID = deviceID
        self.deviceDisplayName = deviceDisplayName
        self.tokenPrefix = tokenPrefix
        self.pinnedFingerprintCanonical = pinnedFingerprintCanonical
        self.grantRawValues = grantRawValues
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.isActive = isActive
    }

    /// Parsed server base URL derived from ``baseURLString``.
    public var baseURL: URL? {
        URL(string: baseURLString)
    }

    /// Parsed certificate fingerprint metadata, if TLS pinning was configured.
    public var pinnedFingerprint: CertificateFingerprint? {
        guard let pinnedFingerprintCanonical else {
            return nil
        }
        return CertificateFingerprint(rawValue: pinnedFingerprintCanonical)
    }

    /// Typed capability grants decoded from ``grantRawValues``.
    public var grants: [DeviceGrant] {
        grantRawValues.compactMap { try? DeviceGrant(wireValue: $0) }
    }

    /// Compact `host[:port]` representation suitable for badges and headers.
    public var hostDisplay: String {
        if let baseURL {
            return ObserveServerURLValidator.hostDisplay(for: baseURL)
        }
        return baseURLString
    }
}

/// Centralized SwiftData schema and container factory for Observe's persisted configuration models.
public enum ObserveModelContainerFactory: Sendable {
    public static var schema: Schema {
        Schema([ServerProfile.self])
    }

    /// Creates a configured SwiftData `ModelContainer` for ``ServerProfile`` persistence.
    ///
    /// Pass `inMemory: true` in unit tests and SwiftUI previews.
    public static func makeContainer(inMemory: Bool = false) throws -> ModelContainer {
        let configuration = ModelConfiguration(
            schema: schema,
            isStoredInMemoryOnly: inMemory
        )
        return try ModelContainer(for: schema, configurations: [configuration])
    }
}
