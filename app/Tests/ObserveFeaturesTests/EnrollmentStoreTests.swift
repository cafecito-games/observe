// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Security
import SwiftData
import Testing

@Suite("EnrollmentStore — QR Scan, Claim, and Error Handling")
struct EnrollmentStoreTests {
    @Test("Valid QR scan claims code, writes Keychain accessibility attribute, and persists profile")
    @MainActor
    func validQRScanClaimsAndPersists() async throws {
        let secretToken = "obs_dev_WVYhC_mQrPI_aM6450_iVSX1TRN0EyQ0663pENMGjpM"
        let claim = EnrollmentClaim(
            deviceID: "dev_8f3b",
            displayName: "On-Call iPhone",
            token: secretToken,
            grants: [.query, .issueStatus, .alertPush],
            createdAt: Date(timeIntervalSince1970: 1_765_200_000)
        )
        let fakeService = FakeEnrollmentService(response: .success(claim))
        let factory = FakeEnrollmentClientFactory(service: fakeService)
        let keychainClient = EnrollmentSpyKeychainClient()
        let keychainStore = ObserveKeychainStore(client: keychainClient)
        let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        let profileStore = ServerProfileStore(modelContainer: container, credentialStore: keychainStore)

        #if os(iOS)
            let store = EnrollmentStore(
                enrollmentClientFactory: factory,
                profileStore: profileStore,
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .authorized),
                deviceDisplayName: "On-Call iPhone"
            )
        #else
            let store = EnrollmentStore(
                enrollmentClientFactory: factory,
                profileStore: profileStore,
                deviceDisplayName: "On-Call Mac"
            )
        #endif
        await store.onAppear()
        store.handleScannedQRString(EnrollmentTestFixtures.prodQRPayload)
        await store.claimScannedPayload()

        let target = try #require(factory.recordedTargets.first)
        #expect(target.serverURL.absoluteString == "https://observe.lhr:8081")
        #expect(target.pinnedFingerprint?.canonicalString == EnrollmentTestFixtures.prodFingerprintHex)
        #expect(fakeService.recordedClaims.first?.code == "7QK4-M2PD-X9VT")
        #expect(
            keychainClient.lastRecordedAccessibility
                == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        )

        try verifyClaimConfirmation(
            store: store,
            profileStore: profileStore,
            keychainStore: keychainStore,
            secretToken: secretToken
        )
    }

    @Test("Malformed or foreign QR is rejected without partial acceptance")
    @MainActor
    func malformedAndForeignQRRejected() throws {
        let store = try EnrollmentTestFixtures.makeStore(
            service: FakeEnrollmentService.empty()
        )

        store.handleScannedQRString("https://example.com/not-observe")
        #expect(store.scannedPayload == nil)
        #expect(store.qrParseError == .foreignPayload)
        #expect(!store.canClaimScannedPayload)

        store.handleScannedQRString("observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=abc&fp=bad")
        #expect(store.scannedPayload == nil)
        #expect(store.qrParseError != nil)
        #expect(!store.canClaimScannedPayload)
    }

    @Test("Invalid, expired, or already-claimed code presents generate-a-new-one message")
    @MainActor
    func invalidOrExpiredCodeShowsGenerateNewOneMessage() async throws {
        let credentialStore = InMemoryCredentialStore()
        let service = FakeEnrollmentService.failing(
            with: .unauthorized(statusCode: 401, message: "invalid or expired enrollment code")
        )
        let store = try EnrollmentTestFixtures.makeStore(
            service: service,
            credentialStore: credentialStore
        )

        store.handleScannedQRString(EnrollmentTestFixtures.prodQRPayload)
        await store.claimScannedPayload()

        #expect(store.step == EnrollmentStore.defaultInitialStep)
        #expect(store.errorGuidance?.kind == .invalidEnrollmentCode)
        #expect(store.errorGuidance?.message == "This code is no longer valid — generate a new one.")
        #expect(store.enrolledProfiles.isEmpty)
        #expect(credentialStore.storedProfileIDs.isEmpty)
    }

    @Test("Unreachable advertised URL names unreachable host and network cause")
    @MainActor
    func unreachableHostNamesCause() async throws {
        let service = FakeEnrollmentService.failing(
            with: .unreachable(message: "A server with the specified hostname could not be found.")
        )
        let store = try EnrollmentTestFixtures.makeStore(service: service)

        store.handleScannedQRString(EnrollmentTestFixtures.prodQRPayload)
        await store.claimScannedPayload()

        #expect(store.step == EnrollmentStore.defaultInitialStep)
        #expect(store.errorGuidance?.kind == .unreachableServer(hostDisplay: "observe.lhr:8081"))
        #expect(store.errorGuidance?.title.contains("observe.lhr:8081") == true)
        #expect(store.errorGuidance?.message.contains("observe.lhr:8081") == true)
        #expect(store.errorGuidance?.message.contains("--advertise-url") == true)
        #expect(store.errorGuidance?.isRetryable == true)
    }

    @Test("Fingerprint mismatch presents explicit re-enrolment prompt rather than generic network error")
    @MainActor
    func fingerprintMismatchPromptsReenrollment() async throws {
        let service = FakeEnrollmentService.failing(
            with: .fingerprintMismatch(
                expected: EnrollmentTestFixtures.prodFingerprintHex,
                actual: EnrollmentTestFixtures.stagingFingerprintHex
            )
        )
        let store = try EnrollmentTestFixtures.makeStore(service: service)

        store.handleScannedQRString(EnrollmentTestFixtures.prodQRPayload)
        await store.claimScannedPayload()

        #expect(store.step == EnrollmentStore.defaultInitialStep)
        #expect(store.errorGuidance?.requiresReenrollment == true)
        #expect(store.errorGuidance?.title.localizedCaseInsensitiveContains("re-enrol") == true)
        #expect(store.errorGuidance?.message.localizedCaseInsensitiveContains("re-enrol") == true)
        if case .reenrollmentRequired(.fingerprintMismatch) = store.errorGuidance?.kind {
            // Expected
        } else {
            Issue.record("Expected fingerprint mismatch re-enrolment guidance")
        }
    }

    #if os(iOS)
        @Test("Denied camera permission offers camera-blocked state leading straight into manual entry")
        @MainActor
        func deniedCameraPermissionRoutesToManualEntry() async throws {
            let deniedStore = try EnrollmentTestFixtures.makeStore(
                service: FakeEnrollmentService.empty(),
                cameraStatus: .denied
            )
            await deniedStore.onAppear()

            #expect(deniedStore.cameraAuthorization == .denied)
            #expect(deniedStore.isCameraBlockedOrUnavailable)
            #expect(!deniedStore.isScannerActive)

            deniedStore.openManualEntry()
            #expect(deniedStore.step == .manualEntry)

            let promptStore = try EnrollmentTestFixtures.makeStore(
                service: FakeEnrollmentService.empty(),
                cameraStatus: .notDetermined,
                requestResult: false
            )
            await promptStore.onAppear()
            #expect(promptStore.cameraAuthorization == .denied)
            #expect(promptStore.isCameraBlockedOrUnavailable)
        }
    #endif

    @MainActor
    private func verifyClaimConfirmation(
        store: EnrollmentStore,
        profileStore: ServerProfileStore,
        keychainStore: ObserveKeychainStore,
        secretToken: String
    ) throws {
        guard case .confirmed(let summary) = store.step else {
            Issue.record("Expected confirmed step, got \(store.step)")
            return
        }
        #expect(summary.serverName == "prod")
        #expect(summary.serverURL.absoluteString == "https://observe.lhr:8081")
        #expect(summary.tokenPrefix == "obs_dev_WVYh…")
        #expect(summary.pinnedFingerprint?.canonicalString == EnrollmentTestFixtures.prodFingerprintHex)
        #expect(summary.grants == [.query, .issueStatus, .alertPush])
        #expect(summary.allowedCapabilityDescriptions.count == 3)
        #expect(summary.deniedCapabilityDescriptions.contains { $0.localizedCaseInsensitiveContains("alert rules") })
        #expect(summary.deniedCapabilityDescriptions.contains { $0.localizedCaseInsensitiveContains("ingest") })

        #expect(!summary.tokenPrefix.contains(secretToken))
        #expect(!summary.description.contains(secretToken))
        #expect(!summary.debugDescription.contains(secretToken))

        let profiles = try profileStore.fetchSnapshots()
        #expect(profiles.count == 1)
        #expect(profiles[0].id == summary.profileID)
        #expect(profiles[0].tokenPrefix == "obs_dev_WVYh…")
        #expect(!profiles[0].tokenPrefix.contains(secretToken))

        let storedCredentials = try #require(try keychainStore.loadCredentials(forProfileID: summary.profileID))
        #expect(storedCredentials.token == secretToken)
        #expect(storedCredentials.pinnedFingerprint?.canonicalString == EnrollmentTestFixtures.prodFingerprintHex)
    }
}
