// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Security

/// Low-level Security.framework Keychain seam enabling deterministic verification of Keychain
/// attributes (such as `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`) in unit tests.
public protocol KeychainClient: Sendable {
    func add(_ attributes: [String: Any]) -> OSStatus
    func copyMatching(_ query: [String: Any]) -> (status: OSStatus, result: AnyObject?)
    func update(_ query: [String: Any], attributesToUpdate: [String: Any]) -> OSStatus
    func delete(_ query: [String: Any]) -> OSStatus
}

/// Production ``KeychainClient`` backed by Security.framework.
public struct SystemKeychainClient: KeychainClient, Sendable {
    public init() {}

    public func add(_ attributes: [String: Any]) -> OSStatus {
        SecItemAdd(attributes as CFDictionary, nil)
    }

    public func copyMatching(_ query: [String: Any]) -> (status: OSStatus, result: AnyObject?) {
        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        return (status, result)
    }

    public func update(_ query: [String: Any], attributesToUpdate: [String: Any]) -> OSStatus {
        SecItemUpdate(query as CFDictionary, attributesToUpdate as CFDictionary)
    }

    public func delete(_ query: [String: Any]) -> OSStatus {
        SecItemDelete(query as CFDictionary)
    }
}

/// Keychain-backed ``CredentialStore`` storing each server's bearer token and pinned certificate
/// fingerprint under `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly` so background push
/// handling succeeds before device unlock while credentials never migrate in backups.
///
/// On macOS, every query sets `kSecUseDataProtectionKeychain: true` so the accessibility attribute
/// is enforced by the data-protection keychain and never silently degraded to the legacy
/// file-based keychain. Missing entitlements fail closed with ``CredentialStoreError/keychainFailure(status:)``.
public final class ObserveKeychainStore: CredentialStore, Sendable {
    /// Default Keychain service scoped to Observe's bundle identifier.
    public static let defaultService = "games.cafecito.platform.observe.credentials"

    /// Required Keychain accessibility level: readable in the background after first unlock and
    /// excluded from backups or device migration.
    public static let requiredAccessibility = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String

    /// Whether this platform requires `kSecUseDataProtectionKeychain: true` on every query.
    public static var requiresDataProtectionKeychain: Bool {
        #if os(macOS)
            return true
        #else
            return false
        #endif
    }

    public let service: String
    public let accessGroup: String?
    private let client: any KeychainClient

    public init(
        service: String = ObserveKeychainStore.defaultService,
        accessGroup: String? = nil,
        client: any KeychainClient = SystemKeychainClient()
    ) {
        self.service = service
        let trimmedGroup = accessGroup?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.accessGroup = trimmedGroup?.isEmpty == false ? trimmedGroup : nil
        self.client = client
    }

    public func saveCredentials(_ credentials: ServerCredentials, forProfileID profileID: String) throws {
        let account = try validatedAccount(profileID)
        let trimmedToken = credentials.token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedToken.isEmpty else {
            throw CredentialStoreError.invalidToken
        }

        let payload = StoredCredentialPayload(
            token: trimmedToken,
            pinnedFingerprint: credentials.pinnedFingerprint?.canonicalString
        )
        let encodedData: Data
        do {
            encodedData = try JSONEncoder().encode(payload)
        } catch {
            throw CredentialStoreError.encodingFailed
        }

        var addQuery = baseQuery(account: account)
        addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        addQuery[kSecValueData as String] = encodedData

        let addStatus = client.add(addQuery)
        if addStatus == errSecSuccess {
            return
        }
        guard addStatus == errSecDuplicateItem else {
            throw CredentialStoreError.keychainFailure(status: addStatus)
        }

        let matchQuery = baseQuery(account: account)
        let attributesToUpdate: [String: Any] = [
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
            kSecValueData as String: encodedData,
        ]
        let updateStatus = client.update(matchQuery, attributesToUpdate: attributesToUpdate)
        guard updateStatus == errSecSuccess else {
            throw CredentialStoreError.keychainFailure(status: updateStatus)
        }
    }

    public func loadCredentials(forProfileID profileID: String) throws -> ServerCredentials? {
        let account = try validatedAccount(profileID)
        var query = baseQuery(account: account)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne

        let (status, result) = client.copyMatching(query)
        if status == errSecItemNotFound {
            return nil
        }
        guard status == errSecSuccess else {
            throw CredentialStoreError.keychainFailure(status: status)
        }
        guard let data = result as? Data else {
            throw CredentialStoreError.decodingFailed
        }

        let payload: StoredCredentialPayload
        do {
            payload = try JSONDecoder().decode(StoredCredentialPayload.self, from: data)
        } catch {
            throw CredentialStoreError.decodingFailed
        }

        let trimmedToken = payload.token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedToken.isEmpty else {
            throw CredentialStoreError.decodingFailed
        }

        let parsedFingerprint: CertificateFingerprint?
        if let rawFingerprint = payload.pinnedFingerprint {
            guard let fingerprint = CertificateFingerprint(rawValue: rawFingerprint) else {
                throw CredentialStoreError.decodingFailed
            }
            parsedFingerprint = fingerprint
        } else {
            parsedFingerprint = nil
        }

        return ServerCredentials(token: trimmedToken, pinnedFingerprint: parsedFingerprint)
    }

    public func deleteCredentials(forProfileID profileID: String) throws {
        let account = try validatedAccount(profileID)
        let query = baseQuery(account: account)

        let status = client.delete(query)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw CredentialStoreError.keychainFailure(status: status)
        }
    }

    private func baseQuery(account: String) -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        if let accessGroup {
            query[kSecAttrAccessGroup as String] = accessGroup
        }
        #if os(macOS)
            query[kSecUseDataProtectionKeychain as String] = true
        #endif
        return query
    }

    private func validatedAccount(_ profileID: String) throws -> String {
        let trimmed = profileID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw CredentialStoreError.invalidProfileID
        }
        return trimmed
    }
}

private struct StoredCredentialPayload: Codable, Sendable {
    let token: String
    let pinnedFingerprint: String?
}
