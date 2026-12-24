// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftData

/// Value snapshot of a persisted ``ServerProfile`` safe to pass across UI states without holding
/// live SwiftData references or secret bearer tokens.
public struct ServerProfileSnapshot: Sendable, Hashable, Identifiable {
    public let id: String
    public let displayName: String
    public let baseURL: URL
    public let deviceID: String
    public let deviceDisplayName: String
    public let tokenPrefix: String
    public let pinnedFingerprint: CertificateFingerprint?
    public let grants: [DeviceGrant]
    public let createdAt: Date
    public let expiresAt: Date?
    public let isActive: Bool

    public var hostDisplay: String {
        ObserveServerURLValidator.hostDisplay(for: baseURL)
    }

    public init(
        id: String,
        displayName: String,
        baseURL: URL,
        deviceID: String,
        deviceDisplayName: String,
        tokenPrefix: String,
        pinnedFingerprint: CertificateFingerprint?,
        grants: [DeviceGrant],
        createdAt: Date,
        expiresAt: Date?,
        isActive: Bool
    ) {
        self.id = id
        self.displayName = displayName
        self.baseURL = baseURL
        self.deviceID = deviceID
        self.deviceDisplayName = deviceDisplayName
        self.tokenPrefix = tokenPrefix
        self.pinnedFingerprint = pinnedFingerprint
        self.grants = grants
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.isActive = isActive
    }
}

/// Input payload describing a newly enrolled server to persist across SwiftData and Keychain.
///
/// The bearer `token` is redacted from `description` and `debugDescription`.
public struct EnrolledServerRegistration: Sendable, CustomStringConvertible, CustomDebugStringConvertible {
    public let profileID: String
    public let displayName: String
    public let serverURL: URL
    public let deviceID: String
    public let deviceDisplayName: String
    public let token: String
    public let pinnedFingerprint: CertificateFingerprint?
    public let grants: [DeviceGrant]
    public let createdAt: Date
    public let expiresAt: Date?
    public let activate: Bool

    public var description: String {
        let tokenPrefix = ObserveTokenRedactor.displayPrefix(for: token)
        return
            "EnrolledServerRegistration(profileID: \(profileID), displayName: \(displayName), "
            + "serverURL: \(serverURL.absoluteString), token: \(tokenPrefix))"
    }

    public var debugDescription: String {
        description
    }

    public init(
        profileID: String = UUID().uuidString,
        displayName: String,
        serverURL: URL,
        deviceID: String,
        deviceDisplayName: String,
        token: String,
        pinnedFingerprint: CertificateFingerprint?,
        grants: [DeviceGrant],
        createdAt: Date,
        expiresAt: Date? = nil,
        activate: Bool = true
    ) {
        self.profileID = profileID
        self.displayName = displayName
        self.serverURL = serverURL
        self.deviceID = deviceID
        self.deviceDisplayName = deviceDisplayName
        self.token = token
        self.pinnedFingerprint = pinnedFingerprint
        self.grants = grants
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.activate = activate
    }
}

/// `@MainActor` repository coordinating SwiftData ``ServerProfile`` metadata persistence with
/// Keychain ``CredentialStore`` secret storage for multi-server enrolment.
@MainActor
public final class ServerProfileStore {
    public let modelContainer: ModelContainer
    private let modelContext: ModelContext
    private let credentialStore: any CredentialStore

    public init(
        modelContainer: ModelContainer,
        credentialStore: any CredentialStore
    ) {
        self.modelContainer = modelContainer
        self.modelContext = ModelContext(modelContainer)
        self.credentialStore = credentialStore
    }

    /// Returns all persisted server profiles ordered oldest-first so enrolment order is stable.
    public func fetchProfiles() throws -> [ServerProfile] {
        let descriptor = FetchDescriptor<ServerProfile>(
            sortBy: [SortDescriptor(\ServerProfile.createdAt, order: .forward)]
        )
        return try modelContext.fetch(descriptor)
    }

    /// Returns lightweight, value-type snapshots of all persisted server profiles.
    public func fetchSnapshots() throws -> [ServerProfileSnapshot] {
        try fetchProfiles().compactMap(Self.snapshot(from:))
    }

    /// Returns the currently active server profile, falling back to the most recently enrolled
    /// profile if none is explicitly marked active.
    public func activeProfile() throws -> ServerProfile? {
        let profiles = try fetchProfiles()
        return profiles.first(where: { $0.isActive }) ?? profiles.last
    }

    /// Saves a newly enrolled server profile and its Keychain credentials atomically without
    /// overwriting existing server profiles.
    ///
    /// Keychain credentials are written first; if SwiftData persistence fails, the newly written
    /// Keychain item is rolled back so no orphaned secret remains.
    @discardableResult
    public func saveEnrolledServer(_ registration: EnrolledServerRegistration) throws -> ServerProfile {
        let credentials = ServerCredentials(
            token: registration.token,
            pinnedFingerprint: registration.pinnedFingerprint
        )
        try credentialStore.saveCredentials(credentials, forProfileID: registration.profileID)

        do {
            if registration.activate {
                let existingProfiles = try fetchProfiles()
                for existingProfile in existingProfiles {
                    existingProfile.isActive = false
                }
            }

            let profile = ServerProfile(
                id: registration.profileID,
                displayName: registration.displayName,
                baseURLString: registration.serverURL.absoluteString,
                deviceID: registration.deviceID,
                deviceDisplayName: registration.deviceDisplayName,
                tokenPrefix: ObserveTokenRedactor.displayPrefix(for: registration.token),
                pinnedFingerprintCanonical: registration.pinnedFingerprint?.canonicalString,
                grantRawValues: registration.grants.map(\.rawValue),
                createdAt: registration.createdAt,
                expiresAt: registration.expiresAt,
                isActive: registration.activate
            )
            modelContext.insert(profile)
            try modelContext.save()
            return profile
        } catch {
            try? credentialStore.deleteCredentials(forProfileID: registration.profileID)
            throw error
        }
    }

    /// Marks the specified server profile as active and persists the selection.
    public func selectActiveProfile(id: String) throws {
        let profiles = try fetchProfiles()
        guard profiles.contains(where: { $0.id == id }) else {
            return
        }
        for profile in profiles {
            profile.isActive = (profile.id == id)
        }
        try modelContext.save()
    }

    /// Loads the Keychain credentials associated with `profileID`.
    public func loadCredentials(forProfileID profileID: String) throws -> ServerCredentials? {
        try credentialStore.loadCredentials(forProfileID: profileID)
    }

    /// Removes a server profile from both SwiftData and Keychain storage.
    public func deleteProfile(id: String) throws {
        let profiles = try fetchProfiles()
        guard let target = profiles.first(where: { $0.id == id }) else {
            try credentialStore.deleteCredentials(forProfileID: id)
            return
        }
        let wasActive = target.isActive
        modelContext.delete(target)
        if wasActive {
            let remaining = profiles.filter { $0.id != id }
            remaining.last?.isActive = true
        }
        try modelContext.save()
        try credentialStore.deleteCredentials(forProfileID: id)
    }

    public static func snapshot(from profile: ServerProfile) -> ServerProfileSnapshot? {
        guard let baseURL = profile.baseURL else {
            return nil
        }
        return ServerProfileSnapshot(
            id: profile.id,
            displayName: profile.displayName,
            baseURL: baseURL,
            deviceID: profile.deviceID,
            deviceDisplayName: profile.deviceDisplayName,
            tokenPrefix: profile.tokenPrefix,
            pinnedFingerprint: profile.pinnedFingerprint,
            grants: profile.grants,
            createdAt: profile.createdAt,
            expiresAt: profile.expiresAt,
            isActive: profile.isActive
        )
    }
}
