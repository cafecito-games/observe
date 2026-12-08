// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Security
import SwiftData
import Testing

@Suite("Enrollment — Manual Entry, Multi-Server Persistence, and Views")
struct EnrollmentPersistenceAndManualTests {
    @Test("Manual entry validates strictly, persists profile + Keychain, and clears secret token")
    @MainActor
    func manualEntryValidationAndPersistence() throws {
        let credentialStore = InMemoryCredentialStore()
        let store = try EnrollmentTestFixtures.makeStore(
            service: FakeEnrollmentService.empty(),
            credentialStore: credentialStore,
            cameraStatus: .denied
        )
        store.openManualEntry()

        // Rejects an insecure HTTP URL: enrolment requires https.
        let secretManualToken = "obs_dev_manual_secret_token_9876543210"
        store.manualServerURL = "http://observe.lhr:8081"
        store.manualToken = secretManualToken
        store.manualFingerprint = EnrollmentTestFixtures.prodFingerprintHex
        store.saveManualEnrollment()
        #expect(store.step == .manualEntry)
        #expect(store.manualValidationError?.localizedCaseInsensitiveContains("https") == true)
        #expect(store.manualValidationError?.contains(secretManualToken) == false)

        // Rejects invalid fingerprint and blank token.
        store.manualServerURL = "https://observe.lhr:8081"
        store.manualFingerprint = "sha256:not-valid"
        store.saveManualEnrollment()
        #expect(store.manualValidationError?.localizedCaseInsensitiveContains("fingerprint") == true)

        store.manualToken = "   "
        store.manualFingerprint = EnrollmentTestFixtures.prodFingerprintHex
        store.saveManualEnrollment()
        #expect(store.manualValidationError?.localizedCaseInsensitiveContains("token") == true)

        // Succeeds with valid HTTPS URL, token, and SHA-256 fingerprint.
        store.manualServerURL = "https://observe.lhr:8081/"
        store.manualProfileName = "prod-manual"
        store.manualToken = secretManualToken
        store.manualFingerprint = EnrollmentTestFixtures.prodFingerprintHex
        store.saveManualEnrollment()

        guard case .confirmed(let summary) = store.step else {
            Issue.record("Expected confirmed step after valid manual enrolment")
            return
        }
        #expect(summary.serverName == "prod-manual")
        #expect(summary.serverURL.absoluteString == "https://observe.lhr:8081")
        #expect(summary.isManualEntry)
        #expect(summary.tokenPrefix == "obs_dev_manu…")
        #expect(!summary.tokenPrefix.contains(secretManualToken))
        #expect(store.manualToken.isEmpty)

        let stored = try #require(try credentialStore.loadCredentials(forProfileID: summary.profileID))
        #expect(stored.token == secretManualToken)
        #expect(stored.pinnedFingerprint?.canonicalString == EnrollmentTestFixtures.prodFingerprintHex)
    }

    @Test("Enrolling a second server persists both profiles and credentials cleanly across relaunch")
    @MainActor
    func multiServerPersistenceAcrossRelaunch() async throws {
        let prodToken = "obs_dev_prod_token_secret_value_11111111"
        let stagingToken = "obs_dev_stag_token_secret_value_22222222"
        let fakeService = EnrollmentTestFixtures.twoServerFakeService(
            prodToken: prodToken,
            stagingToken: stagingToken
        )

        let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        let credentialStore = InMemoryCredentialStore()
        let store = EnrollmentStore(
            enrollmentClientFactory: FakeEnrollmentClientFactory(service: fakeService),
            profileStore: ServerProfileStore(modelContainer: container, credentialStore: credentialStore),
            cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .authorized),
            deviceDisplayName: "On-Call iPhone"
        )

        let firstSummary = try await enrolQR(EnrollmentTestFixtures.prodQRPayload, using: store)
        store.startAddingAnotherServer()
        let secondSummary = try await enrolQR(EnrollmentTestFixtures.stagingQRPayload, using: store)
        #expect(firstSummary.profileID != secondSummary.profileID)

        // Simulate app relaunch with fresh store instances over the same SwiftData container.
        let relaunchedProfileStore = ServerProfileStore(
            modelContainer: container,
            credentialStore: credentialStore
        )
        let relaunchedStore = EnrollmentStore(
            enrollmentClientFactory: FakeEnrollmentClientFactory(service: fakeService),
            profileStore: relaunchedProfileStore,
            cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .authorized)
        )
        await relaunchedStore.onAppear()

        #expect(relaunchedStore.enrolledProfiles.count == 2)
        #expect(relaunchedStore.enrolledProfiles[0].displayName == "prod")
        #expect(!relaunchedStore.enrolledProfiles[0].isActive)
        #expect(relaunchedStore.enrolledProfiles[1].displayName == "staging")
        #expect(relaunchedStore.enrolledProfiles[1].isActive)

        let loadedProd = try #require(try relaunchedProfileStore.loadCredentials(forProfileID: firstSummary.profileID))
        let loadedStaging = try #require(
            try relaunchedProfileStore.loadCredentials(forProfileID: secondSummary.profileID)
        )
        #expect(loadedProd.token == prodToken)
        #expect(loadedStaging.token == stagingToken)

        try relaunchedProfileStore.selectActiveProfile(id: firstSummary.profileID)
        let reloadedActive = try #require(
            try ServerProfileStore(modelContainer: container, credentialStore: credentialStore).activeProfile()
        )
        #expect(reloadedActive.id == firstSummary.profileID)
    }

    @Test("Keychain write failure redacts token and retries local persistence without replaying claim")
    @MainActor
    func keychainFailureRollsBackAndRetriesLocalPersistenceOnly() async throws {
        let secretToken = "obs_dev_secret_that_must_never_leak_7777"
        let claim = EnrollmentClaim(
            deviceID: "dev_err",
            displayName: "iPhone",
            token: secretToken,
            grants: [.query],
            createdAt: Date(timeIntervalSince1970: 1_765_200_000)
        )
        let fakeService = FakeEnrollmentService(response: .success(claim))
        let credentialStore = InMemoryCredentialStore()
        credentialStore.setSaveError(.keychainFailure(status: errSecInteractionNotAllowed))

        let store = try EnrollmentTestFixtures.makeStore(
            service: fakeService,
            credentialStore: credentialStore,
            cameraStatus: .authorized
        )
        store.handleScannedQRString(EnrollmentTestFixtures.prodQRPayload)
        await store.claimScannedPayload()

        #expect(store.step == .scanner)
        #expect(store.enrolledProfiles.isEmpty)
        #expect(store.scannedPayload == nil)
        #expect(store.hasPendingPersistence)
        #expect(fakeService.claimEnrollmentCallCount == 1)

        let guidanceMessage = try #require(store.errorGuidance?.message)
        #expect(!guidanceMessage.contains(secretToken))
        if case .failed(let observeError) = store.claimPhase {
            let errorDescription = try #require(observeError.errorDescription)
            #expect(!errorDescription.contains(secretToken))
        } else {
            Issue.record("Expected claimPhase to be .failed")
        }

        // Recover Keychain and retry local persistence only — the consumed code is NOT replayed.
        credentialStore.setSaveError(nil)
        store.retryPendingPersistence()

        #expect(fakeService.claimEnrollmentCallCount == 1)
        #expect(!store.hasPendingPersistence)
        guard case .confirmed(let summary) = store.step else {
            Issue.record("Expected confirmed step after local persistence retry")
            return
        }
        let persisted = try #require(try credentialStore.loadCredentials(forProfileID: summary.profileID))
        #expect(persisted.token == secretToken)
    }

    @Test("ObserveRootView surfaces persistent storage failure instead of falling back to in-memory")
    @MainActor
    func rootViewFailsClosedWhenPersistentStorageUnavailable() {
        struct PersistentStoreOpenError: Error, LocalizedError {
            var errorDescription: String? { "Disk full while opening SwiftData store." }
        }

        let rootView = ObserveRootView(
            credentialStore: InMemoryCredentialStore(),
            enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
            cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
            persistentContainerProvider: {
                throw PersistentStoreOpenError()
            }
        )

        #expect(!rootView.isStorageAvailable)
        #expect(rootView.storageErrorMessage == "Disk full while opening SwiftData store.")
    }

    @Test("Constructs enrolment SwiftUI views on MainActor")
    @MainActor
    func constructsEnrollmentViews() throws {
        let store = try EnrollmentTestFixtures.makeStore(
            service: FakeEnrollmentService.empty(),
            cameraStatus: .denied
        )
        let summary = EnrolledServerSummary(
            profileID: "p1",
            serverName: "prod",
            serverURL: URL(string: "https://observe.lhr:8081")!,
            deviceID: "dev_1",
            deviceDisplayName: "iPhone",
            tokenPrefix: "obs_dev_8f3b…",
            pinnedFingerprint: CertificateFingerprint(rawValue: EnrollmentTestFixtures.prodFingerprintHex),
            grants: DeviceGrant.knownGrants,
            createdAt: Date(timeIntervalSince1970: 1_765_200_000),
            expiresAt: nil,
            isManualEntry: false
        )
        let banner = ObserveReenrollmentBanner(
            guidance: ObserveError.fingerprintMismatch(
                expected: EnrollmentTestFixtures.prodFingerprintHex,
                actual: EnrollmentTestFixtures.stagingFingerprintHex
            ).presentationGuidance(serverURL: summary.serverURL)
        )

        #expect(String(describing: type(of: EnrollmentFlowView(store: store))) == "EnrollmentFlowView")
        #expect(String(describing: type(of: EnrollmentScannerView(store: store))) == "EnrollmentScannerView")
        #expect(String(describing: type(of: ManualEnrollView(store: store))) == "ManualEnrollView")
        #expect(
            String(
                describing: type(
                    of: EnrollDoneView(summary: summary, onStartTriaging: {}, onAddAnotherServer: {})
                )
            ) == "EnrollDoneView"
        )
        #expect(String(describing: type(of: banner)) == "ObserveReenrollmentBanner")
    }

    @MainActor
    private func enrolQR(_ payload: String, using store: EnrollmentStore) async throws -> EnrolledServerSummary {
        store.handleScannedQRString(payload)
        await store.claimScannedPayload()
        guard case .confirmed(let summary) = store.step else {
            throw EnrollmentTestFailure(message: "Expected confirmed step after enrolling \(payload)")
        }
        return summary
    }
}

private struct EnrollmentTestFailure: Error {
    let message: String
}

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

    @MainActor
    static func makeStore(
        service: any EnrollmentService,
        credentialStore: any CredentialStore = InMemoryCredentialStore(),
        cameraStatus: CameraAuthorizationStatus,
        requestResult: Bool = false
    ) throws -> EnrollmentStore {
        let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        let profileStore = ServerProfileStore(
            modelContainer: container,
            credentialStore: credentialStore
        )
        return EnrollmentStore(
            enrollmentClientFactory: FakeEnrollmentClientFactory(service: service),
            profileStore: profileStore,
            cameraAuthorizationProvider: EnrollmentStubCameraProvider(
                initialStatus: cameraStatus,
                requestResult: requestResult
            ),
            deviceDisplayName: "On-Call iPhone"
        )
    }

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
