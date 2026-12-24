// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Security
import Testing

@Suite("ObserveKeychainStore")
struct ObserveKeychainStoreTests {
    internal static let sampleFingerprint = CertificateFingerprint(
        rawValue: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    )!

    @Test("Stores credentials with kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly and bundle service prefix")
    func storesCredentialsWithRequiredAccessibilityAttribute() throws {
        let client = RecordingKeychainClient()
        let store = ObserveKeychainStore(client: client)
        let secretToken = "obs_dev_super_secret_token_for_keychain_123456"

        #expect(store.service == "games.cafecito.platform.observe.credentials")
        #expect(
            ObserveKeychainStore.requiredAccessibility
                == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        )

        let credentials = ServerCredentials(
            token: secretToken,
            pinnedFingerprint: Self.sampleFingerprint
        )
        try store.saveCredentials(credentials, forProfileID: "profile-prod")

        let addRecord = try #require(client.recordedAdds.first)
        #expect(addRecord.itemClass == (kSecClassGenericPassword as String))
        #expect(addRecord.service == "games.cafecito.platform.observe.credentials")
        #expect(addRecord.account == "profile-prod")
        #expect(
            addRecord.accessibility == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        )
        #if os(macOS)
            #expect(ObserveKeychainStore.requiresDataProtectionKeychain)
            #expect(addRecord.useDataProtectionKeychain == true)
        #else
            #expect(!ObserveKeychainStore.requiresDataProtectionKeychain)
        #endif

        let loaded = try #require(try store.loadCredentials(forProfileID: "profile-prod"))
        #expect(loaded == credentials)
        #expect(loaded.token == secretToken)
        #expect(loaded.pinnedFingerprint == Self.sampleFingerprint)
        #if os(macOS)
            let loadRecord = try #require(client.recordedLoads.first)
            #expect(loadRecord.useDataProtectionKeychain == true)
        #endif
    }

    @Test("Updates existing Keychain item while enforcing kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly")
    func updatesExistingItemWithRequiredAccessibility() throws {
        let client = RecordingKeychainClient()
        let store = ObserveKeychainStore(client: client)

        let first = ServerCredentials(
            token: "obs_dev_first_token_secret_value_0001",
            pinnedFingerprint: Self.sampleFingerprint
        )
        let rotatedFingerprint = try #require(
            CertificateFingerprint(
                rawValue: "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
            )
        )
        let second = ServerCredentials(
            token: "obs_dev_second_token_secret_value_0002",
            pinnedFingerprint: rotatedFingerprint
        )

        try store.saveCredentials(first, forProfileID: "profile-1")
        try store.saveCredentials(second, forProfileID: "profile-1")

        let updateRecord = try #require(client.recordedUpdates.first)
        #expect(updateRecord.service == ObserveKeychainStore.defaultService)
        #expect(updateRecord.account == "profile-1")
        #expect(
            updateRecord.accessibility
                == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        )

        let loaded = try #require(try store.loadCredentials(forProfileID: "profile-1"))
        #expect(loaded == second)
    }

    @Test("Loads nil when missing, deletes idempotently, and surfaces OSStatus errors without leaking tokens")
    func handlesMissingDeleteAndErrorsSafely() throws {
        let client = RecordingKeychainClient()
        let store = ObserveKeychainStore(client: client)

        #expect(try store.loadCredentials(forProfileID: "nonexistent") == nil)
        try store.deleteCredentials(forProfileID: "nonexistent")

        let secretToken = "obs_dev_never_leak_this_secret_token_999"
        try store.saveCredentials(
            ServerCredentials(token: secretToken, pinnedFingerprint: Self.sampleFingerprint),
            forProfileID: "profile-a"
        )
        try store.deleteCredentials(forProfileID: "profile-a")
        #expect(try store.loadCredentials(forProfileID: "profile-a") == nil)

        client.setForcedAddStatus(errSecInteractionNotAllowed)
        do {
            try store.saveCredentials(
                ServerCredentials(token: secretToken, pinnedFingerprint: nil),
                forProfileID: "profile-b"
            )
            Issue.record("Expected keychainFailure error")
        } catch let error as CredentialStoreError {
            #expect(error == .keychainFailure(status: errSecInteractionNotAllowed))
            let description = error.errorDescription ?? ""
            #expect(!description.contains(secretToken))
        }
    }

    @Test("Redacts full token in ServerCredentials descriptions and ObserveTokenRedactor")
    func redactsFullTokens() {
        let deviceToken = "obs_dev_WVYhC_mQrPI_aM6450_iVSX1TRN0EyQ0663pENMGjpM"
        let credentials = ServerCredentials(
            token: deviceToken,
            pinnedFingerprint: Self.sampleFingerprint
        )

        #expect(credentials.tokenPrefix == "obs_dev_WVYh…")
        #expect(!credentials.tokenPrefix.contains(deviceToken))
        #expect(!credentials.description.contains(deviceToken))
        #expect(!credentials.debugDescription.contains(deviceToken))

        let shortToken = "short123"
        #expect(ObserveTokenRedactor.displayPrefix(for: shortToken) == "***")
        #expect(!ObserveTokenRedactor.displayPrefix(for: shortToken).contains(shortToken))

        let scrubbed = ObserveTokenRedactor.scrub(
            deviceToken,
            from: "Failed saving \(deviceToken) to Keychain"
        )
        #expect(!scrubbed.contains(deviceToken))
        #expect(scrubbed.contains("<redacted>"))
    }
}

internal struct KeychainWriteRecord: Sendable {
    let itemClass: String?
    let service: String?
    let account: String?
    let accessibility: String?
    let accessGroup: String?
    let useDataProtectionKeychain: Bool?
}

internal final class RecordingKeychainClient: KeychainClient, @unchecked Sendable {
    private struct KeychainStorageKey: Hashable {
        let service: String
        let account: String
    }

    private let lock = NSLock()
    private var items: [KeychainStorageKey: Data] = [:]
    private var adds: [KeychainWriteRecord] = []
    private var updates: [KeychainWriteRecord] = []
    private var loads: [KeychainWriteRecord] = []
    private var deletes: [KeychainWriteRecord] = []
    private var forcedAddStatus: OSStatus?

    var recordedAdds: [KeychainWriteRecord] {
        lock.withLock { adds }
    }

    var recordedUpdates: [KeychainWriteRecord] {
        lock.withLock { updates }
    }

    var recordedLoads: [KeychainWriteRecord] {
        lock.withLock { loads }
    }

    var recordedDeletes: [KeychainWriteRecord] {
        lock.withLock { deletes }
    }

    func setForcedAddStatus(_ status: OSStatus?) {
        lock.withLock { forcedAddStatus = status }
    }

    func add(_ attributes: [String: Any]) -> OSStatus {
        let record = KeychainWriteRecord(
            itemClass: attributes[kSecClass as String] as? String,
            service: attributes[kSecAttrService as String] as? String,
            account: attributes[kSecAttrAccount as String] as? String,
            accessibility: attributes[kSecAttrAccessible as String] as? String,
            accessGroup: attributes[kSecAttrAccessGroup as String] as? String,
            useDataProtectionKeychain: attributes[kSecUseDataProtectionKeychain as String] as? Bool
        )
        let data = attributes[kSecValueData as String] as? Data

        return lock.withLock {
            adds.append(record)
            if let forced = forcedAddStatus {
                return forced
            }
            guard let service = record.service, let account = record.account, let data else {
                return errSecParam
            }
            let key = KeychainStorageKey(service: service, account: account)
            if items[key] != nil {
                return errSecDuplicateItem
            }
            items[key] = data
            return errSecSuccess
        }
    }

    func copyMatching(_ query: [String: Any]) -> (status: OSStatus, result: AnyObject?) {
        let service = query[kSecAttrService as String] as? String
        let account = query[kSecAttrAccount as String] as? String
        let record = KeychainWriteRecord(
            itemClass: query[kSecClass as String] as? String,
            service: service,
            account: account,
            accessibility: nil,
            accessGroup: query[kSecAttrAccessGroup as String] as? String,
            useDataProtectionKeychain: query[kSecUseDataProtectionKeychain as String] as? Bool
        )
        lock.withLock { loads.append(record) }
        guard let service, let account else {
            return (errSecParam, nil)
        }
        let key = KeychainStorageKey(service: service, account: account)
        let found = lock.withLock { items[key] }
        guard let found else {
            return (errSecItemNotFound, nil)
        }
        return (errSecSuccess, found as NSData)
    }

    func update(_ query: [String: Any], attributesToUpdate: [String: Any]) -> OSStatus {
        let service = query[kSecAttrService as String] as? String
        let account = query[kSecAttrAccount as String] as? String
        let accessibility = attributesToUpdate[kSecAttrAccessible as String] as? String
        let data = attributesToUpdate[kSecValueData as String] as? Data

        let record = KeychainWriteRecord(
            itemClass: query[kSecClass as String] as? String,
            service: service,
            account: account,
            accessibility: accessibility,
            accessGroup: query[kSecAttrAccessGroup as String] as? String,
            useDataProtectionKeychain: query[kSecUseDataProtectionKeychain as String] as? Bool
        )

        return lock.withLock {
            updates.append(record)
            guard let service, let account, let data else {
                return errSecParam
            }
            let key = KeychainStorageKey(service: service, account: account)
            guard items[key] != nil else {
                return errSecItemNotFound
            }
            items[key] = data
            return errSecSuccess
        }
    }

    func delete(_ query: [String: Any]) -> OSStatus {
        let service = query[kSecAttrService as String] as? String
        let account = query[kSecAttrAccount as String] as? String
        let record = KeychainWriteRecord(
            itemClass: query[kSecClass as String] as? String,
            service: service,
            account: account,
            accessibility: nil,
            accessGroup: query[kSecAttrAccessGroup as String] as? String,
            useDataProtectionKeychain: query[kSecUseDataProtectionKeychain as String] as? Bool
        )
        lock.withLock { deletes.append(record) }
        guard let service, let account else {
            return errSecParam
        }
        let key = KeychainStorageKey(service: service, account: account)
        return lock.withLock {
            if items.removeValue(forKey: key) != nil {
                return errSecSuccess
            }
            return errSecItemNotFound
        }
    }
}
