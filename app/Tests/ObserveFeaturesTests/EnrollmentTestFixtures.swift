// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Security
import SwiftData

internal enum EnrollmentTestFixtures {
    static let prodFingerprintHex =
        "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    static let stagingFingerprintHex =
        "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

    static let prodQRPayload =
        "observe://enroll?code=7QK4-M2PD-X9VT"
        + "&fp=sha256%3A0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        + "&label=prod"
        + "&url=https%3A%2F%2Fobserve.lhr%3A8081"

    static let stagingQRPayload =
        "observe://enroll?code=9ZX8-K4LM-Q2WR"
        + "&fp=sha256%3Afedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
        + "&label=staging"
        + "&url=https%3A%2F%2Fstaging.observe.example.com%3A8443"

    #if os(iOS)
        @MainActor
        static func makeStore(
            service: any EnrollmentService,
            credentialStore: any CredentialStore = InMemoryCredentialStore(),
            cameraStatus: CameraAuthorizationStatus = .authorized,
            requestResult: Bool = false
        ) throws -> EnrollmentStore {
            let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
            let profileStore = ServerProfileStore(
                modelContainer: container,
                credentialStore: credentialStore
            )
            return makeStore(
                service: service,
                profileStore: profileStore,
                cameraStatus: cameraStatus,
                requestResult: requestResult,
                deviceDisplayName: "On-Call iPhone"
            )
        }

        @MainActor
        static func makeStore(
            service: any EnrollmentService,
            profileStore: ServerProfileStore,
            cameraStatus: CameraAuthorizationStatus = .authorized,
            requestResult: Bool = false,
            deviceDisplayName: String? = nil
        ) -> EnrollmentStore {
            EnrollmentStore(
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: service),
                profileStore: profileStore,
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(
                    initialStatus: cameraStatus,
                    requestResult: requestResult
                ),
                deviceDisplayName: deviceDisplayName
            )
        }
    #else
        @MainActor
        static func makeStore(
            service: any EnrollmentService,
            credentialStore: any CredentialStore = InMemoryCredentialStore()
        ) throws -> EnrollmentStore {
            let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
            let profileStore = ServerProfileStore(
                modelContainer: container,
                credentialStore: credentialStore
            )
            return makeStore(
                service: service,
                profileStore: profileStore,
                deviceDisplayName: "On-Call Mac"
            )
        }

        @MainActor
        static func makeStore(
            service: any EnrollmentService,
            profileStore: ServerProfileStore,
            deviceDisplayName: String? = nil
        ) -> EnrollmentStore {
            EnrollmentStore(
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: service),
                profileStore: profileStore,
                deviceDisplayName: deviceDisplayName
            )
        }
    #endif

    static func twoServerFakeService(prodToken: String, stagingToken: String) -> FakeEnrollmentService {
        let service = FakeEnrollmentService()
        service.enqueueResponse(
            .success(
                EnrollmentClaim(
                    deviceID: "dev_prod_1",
                    displayName: "On-Call iPhone",
                    token: prodToken,
                    grants: [.query, .issueStatus, .alertPush],
                    createdAt: Date(timeIntervalSince1970: 1_765_200_000)
                )
            )
        )
        service.enqueueResponse(
            .success(
                EnrollmentClaim(
                    deviceID: "dev_staging_2",
                    displayName: "On-Call iPhone",
                    token: stagingToken,
                    grants: [.query, .issueStatus],
                    createdAt: Date(timeIntervalSince1970: 1_765_200_120)
                )
            )
        )
        return service
    }
}

#if os(iOS)
    internal struct EnrollmentStubCameraProvider: CameraAuthorizationProviding, Sendable {
        let initialStatus: CameraAuthorizationStatus
        let requestResult: Bool

        init(initialStatus: CameraAuthorizationStatus, requestResult: Bool = false) {
            self.initialStatus = initialStatus
            self.requestResult = requestResult
        }

        func authorizationStatus() -> CameraAuthorizationStatus {
            initialStatus
        }

        func requestAccess() async -> Bool {
            requestResult
        }
    }
#endif

internal final class EnrollmentSpyKeychainClient: KeychainClient, @unchecked Sendable {
    private let lock = NSLock()
    private var items: [String: Data] = [:]
    private var lastAccessibility: String?

    var lastRecordedAccessibility: String? {
        lock.withLock { lastAccessibility }
    }

    func add(_ attributes: [String: Any]) -> OSStatus {
        let account = attributes[kSecAttrAccount as String] as? String
        let accessibility = attributes[kSecAttrAccessible as String] as? String
        let data = attributes[kSecValueData as String] as? Data
        return lock.withLock {
            lastAccessibility = accessibility
            guard let account, let data else {
                return errSecParam
            }
            if items[account] != nil {
                return errSecDuplicateItem
            }
            items[account] = data
            return errSecSuccess
        }
    }

    func copyMatching(_ query: [String: Any]) -> (status: OSStatus, result: AnyObject?) {
        guard let account = query[kSecAttrAccount as String] as? String else {
            return (errSecParam, nil)
        }
        guard let found = lock.withLock({ items[account] }) else {
            return (errSecItemNotFound, nil)
        }
        return (errSecSuccess, found as NSData)
    }

    func update(_ query: [String: Any], attributesToUpdate: [String: Any]) -> OSStatus {
        let account = query[kSecAttrAccount as String] as? String
        let accessibility = attributesToUpdate[kSecAttrAccessible as String] as? String
        let data = attributesToUpdate[kSecValueData as String] as? Data
        return lock.withLock {
            lastAccessibility = accessibility
            guard let account, let data, items[account] != nil else {
                return errSecItemNotFound
            }
            items[account] = data
            return errSecSuccess
        }
    }

    func delete(_ query: [String: Any]) -> OSStatus {
        guard let account = query[kSecAttrAccount as String] as? String else {
            return errSecParam
        }
        return lock.withLock {
            items.removeValue(forKey: account) != nil ? errSecSuccess : errSecItemNotFound
        }
    }
}
