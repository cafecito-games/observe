// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Security
import Testing

#if os(macOS)
    @Suite("ObserveKeychainStore (macOS Data-Protection Keychain)")
    struct ObserveKeychainStoreMacOSTests {
        @Test("macOS sets kSecUseDataProtectionKeychain on all operations and fails closed")
        func macOSEnforcesDataProtectionKeychainAndFailsClosed() throws {
            let client = RecordingKeychainClient()
            let store = ObserveKeychainStore(
                service: "games.cafecito.platform.observe.test.dp",
                accessGroup: "TEAM.games.cafecito.platform.observe.mac",
                client: client
            )

            let initial = ServerCredentials(
                token: "obs_dev_mac_dp_token_123456",
                pinnedFingerprint: ObserveKeychainStoreTests.sampleFingerprint
            )
            let rotated = ServerCredentials(
                token: "obs_dev_mac_dp_token_654321",
                pinnedFingerprint: nil
            )

            try store.saveCredentials(initial, forProfileID: "mac-profile")
            try store.saveCredentials(rotated, forProfileID: "mac-profile")
            let loaded = try #require(try store.loadCredentials(forProfileID: "mac-profile"))
            #expect(loaded == rotated)
            try store.deleteCredentials(forProfileID: "mac-profile")

            #expect(client.recordedAdds.allSatisfy { $0.useDataProtectionKeychain == true })
            #expect(client.recordedUpdates.allSatisfy { $0.useDataProtectionKeychain == true })
            #expect(client.recordedLoads.allSatisfy { $0.useDataProtectionKeychain == true })
            #expect(client.recordedDeletes.allSatisfy { $0.useDataProtectionKeychain == true })
            #expect(
                client.recordedAdds.allSatisfy {
                    $0.accessGroup == "TEAM.games.cafecito.platform.observe.mac"
                }
            )

            let addCountBefore = client.recordedAdds.count
            client.setForcedAddStatus(errSecMissingEntitlement)
            do {
                try store.saveCredentials(initial, forProfileID: "mac-entitlement-missing")
                Issue.record("Expected errSecMissingEntitlement to fail closed")
            } catch let error as CredentialStoreError {
                #expect(error == .keychainFailure(status: errSecMissingEntitlement))
                #expect(client.recordedAdds.count == addCountBefore + 1)
                #expect(client.recordedAdds.last?.useDataProtectionKeychain == true)
            }
        }

        @Test("Live macOS SystemKeychainClient enforces data-protection keychain semantics")
        func liveMacOSDataProtectionKeychainSemantics() throws {
            let service = "games.cafecito.platform.observe.test.dp.\(UUID().uuidString)"
            let account = "dp-roundtrip-profile"
            let store = ObserveKeychainStore(service: service, client: SystemKeychainClient())
            let credentials = ServerCredentials(
                token: "obs_dev_live_mac_dp_roundtrip_token_987654",
                pinnedFingerprint: ObserveKeychainStoreTests.sampleFingerprint
            )
            defer { try? store.deleteCredentials(forProfileID: account) }

            do {
                try store.saveCredentials(credentials, forProfileID: account)
            } catch CredentialStoreError.keychainFailure(let status) {
                if status == errSecMissingEntitlement {
                    assertLegacyKeychainMissing(service: service, account: account)
                    return
                }
                throw CredentialStoreError.keychainFailure(status: status)
            }

            let loaded = try #require(try store.loadCredentials(forProfileID: account))
            #expect(loaded == credentials)
            try assertDataProtectionAccessibility(service: service, account: account)
            assertLegacyKeychainMissing(service: service, account: account)

            try store.deleteCredentials(forProfileID: account)
            #expect(try store.loadCredentials(forProfileID: account) == nil)
        }

        private func assertLegacyKeychainMissing(service: String, account: String) {
            let legacyQuery: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: service,
                kSecAttrAccount as String: account,
                kSecUseDataProtectionKeychain as String: false,
                kSecReturnData as String: true,
            ]
            var legacyResult: AnyObject?
            let legacyStatus = SecItemCopyMatching(legacyQuery as CFDictionary, &legacyResult)
            #expect(legacyStatus == errSecItemNotFound)
        }

        private func assertDataProtectionAccessibility(service: String, account: String) throws {
            let attrQuery: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: service,
                kSecAttrAccount as String: account,
                kSecUseDataProtectionKeychain as String: true,
                kSecReturnAttributes as String: true,
                kSecMatchLimit as String: kSecMatchLimitOne,
            ]
            var rawAttrs: AnyObject?
            let attrStatus = SecItemCopyMatching(attrQuery as CFDictionary, &rawAttrs)
            #expect(attrStatus == errSecSuccess)
            let attrs = try #require(rawAttrs as? [String: Any])
            #expect(
                (attrs[kSecAttrAccessible as String] as? String)
                    == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
            )
        }
    }
#endif
