// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import Testing

@Suite("Enrollment Deep Links — observe://enroll Routing & Explicit Confirmation")
struct EnrollmentDeepLinkTests {
    private static let secretCode = "7QK4-M2PD-X9VT"

    private static var validPinnedURL: URL {
        URL(string: EnrollmentTestFixtures.prodQRPayload)!
    }

    private static var validUnpinnedURL: URL {
        URL(
            string:
                "observe://enroll?url=https%3A%2F%2Fstaging.observe.example.com%3A8443"
                + "&code=UNPINNED-CODE-99&label=Staging%20EU"
        )!
    }

    @Test("Unenrolled first-run state stages deep link for explicit confirmation without auto-claiming")
    @MainActor
    func unenrolledDeepLinkStagesConfirmationWithoutAutoClaim() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let claim = EnrollmentClaim(
            deviceID: "dev_deeplink_1",
            displayName: "On-Call iPhone",
            token: "obs_dev_deeplink_token_1111111111",
            grants: [.query, .issueStatus, .alertPush],
            createdAt: Date(timeIntervalSince1970: 1_765_200_000)
        )
        let fakeService = FakeEnrollmentService(response: .success(claim))
        let shellStore = makeFirstRunShellStore(harness: harness, enrollmentService: fakeService)

        #expect(shellStore.rootRoute == .enrollment(notice: nil))
        let previousPresentationID = shellStore.enrollmentPresentationID

        let handled = shellStore.handleIncomingURL(Self.validPinnedURL)
        #expect(handled)
        #expect(shellStore.rootRoute == .enrollment(notice: nil))
        #expect(!shellStore.isPresentingAddServerSheet)
        #expect(shellStore.enrollmentPresentationID != previousPresentationID)
        #expect(fakeService.recordedClaims.isEmpty)

        // Ensure PendingEnrollmentDeepLink redacts the raw single-use code.
        let pending = try #require(shellStore.pendingDeepLinkEnrollment)
        #expect(!pending.description.contains(Self.secretCode))
        #expect(!pending.debugDescription.contains(Self.secretCode))

        // Constructing the enrolment store lands directly in link confirmation with no auto-claim
        // and without prompting for camera access.
        let enrollmentStore = shellStore.makeEnrollmentStore()
        await enrollmentStore.onAppear()

        #expect(enrollmentStore.step == .linkConfirmation)
        #if os(iOS)
            #expect(enrollmentStore.cameraAuthorization == .notDetermined)
        #endif
        #expect(enrollmentStore.scannedPayload?.serverURL.absoluteString == "https://observe.lhr:8081")
        #expect(enrollmentStore.scannedPayload?.label == "prod")
        #expect(
            enrollmentStore.scannedPayload?.pinnedFingerprint?.canonicalString
                == EnrollmentTestFixtures.prodFingerprintHex
        )
        #expect(enrollmentStore.canClaimScannedPayload)
        #expect(fakeService.recordedClaims.isEmpty)

        // Explicit tap on Enroll claims the single-use code and transitions to confirmation.
        await enrollmentStore.claimScannedPayload()
        #expect(fakeService.recordedClaims.count == 1)
        #expect(fakeService.recordedClaims[0].code == Self.secretCode)

        guard case .confirmed(let summary) = enrollmentStore.step else {
            Issue.record("Expected confirmed step after explicit claim, got \(enrollmentStore.step)")
            return
        }
        #expect(summary.serverName == "prod")

        await shellStore.handleEnrollmentCompleted(summary)
        #expect(shellStore.rootRoute == .mainShell(activeServerID: summary.profileID))
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
    }

    @Test("Already-enrolled shell presents confirmation sheet and cancelling leaves existing server untouched")
    @MainActor
    func alreadyEnrolledDeepLinkCancelPreservesExistingServer() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let fakeService = FakeEnrollmentService.empty()
        let shellStore = makeShellStore(harness: harness, enrollmentService: fakeService)
        harness.populateAllStacks(on: shellStore.router)

        #expect(shellStore.handleIncomingURL(Self.validUnpinnedURL))
        #expect(shellStore.rootRoute == .mainShell(activeServerID: prodID))
        #expect(shellStore.activeServer?.id == prodID)
        #expect(shellStore.isPresentingAddServerSheet)
        #expect(!shellStore.router.issuesPath.isEmpty)
        #expect(fakeService.recordedClaims.isEmpty)

        shellStore.dismissAddServerSheet()
        #expect(!shellStore.isPresentingAddServerSheet)
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
        #expect(shellStore.activeServer?.id == prodID)
        #expect(shellStore.enrolledProfiles.count == 1)
        #expect(fakeService.recordedClaims.isEmpty)
    }

    @Test("Already-enrolled deep link confirms and adds a second server while preserving existing credentials")
    @MainActor
    func alreadyEnrolledDeepLinkAddsSecondServerOnExplicitConfirm() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingClaim = EnrollmentClaim(
            deviceID: "dev_staging_2",
            displayName: "On-Call iPhone",
            token: "obs_dev_staging_token_2222222222",
            grants: [.query, .issueStatus],
            createdAt: Date(timeIntervalSince1970: 1_765_200_100)
        )
        let fakeService = FakeEnrollmentService(response: .success(stagingClaim))
        let shellStore = makeShellStore(harness: harness, enrollmentService: fakeService)

        #expect(shellStore.handleIncomingURL(Self.validUnpinnedURL))
        #expect(shellStore.isPresentingAddServerSheet)

        let enrollmentStore = shellStore.makeEnrollmentStore()
        #expect(enrollmentStore.step == .linkConfirmation)
        #expect(enrollmentStore.scannedPayload?.serverURL.absoluteString == "https://staging.observe.example.com:8443")
        #expect(enrollmentStore.scannedPayload?.pinnedFingerprint == nil)
        #expect(enrollmentStore.scannedPayload?.label == "Staging EU")
        #expect(fakeService.recordedClaims.isEmpty)

        await enrollmentStore.claimScannedPayload()
        #expect(fakeService.recordedClaims.count == 1)
        #expect(fakeService.recordedClaims[0].code == "UNPINNED-CODE-99")

        guard case .confirmed(let summary) = enrollmentStore.step else {
            Issue.record("Expected confirmed step after explicit claim, got \(enrollmentStore.step)")
            return
        }
        await shellStore.handleEnrollmentCompleted(summary)

        #expect(!shellStore.isPresentingAddServerSheet)
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
        #expect(shellStore.activeServer?.id == summary.profileID)
        #expect(shellStore.enrolledProfiles.count == 2)
        #expect(
            try harness.credentialStore.loadCredentials(forProfileID: prodID)?.token
                == "obs_dev_prod_token_1111111111"
        )
        #expect(
            try harness.credentialStore.loadCredentials(forProfileID: summary.profileID)?.token
                == "obs_dev_staging_token_2222222222"
        )
    }

    @Test("Ignores observe://github/callback and unrelated URLs without disturbing shell state")
    @MainActor
    func ignoresGitHubCallbackAndUnrelatedURLs() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        let fakeService = FakeEnrollmentService.empty()
        let shellStore = makeShellStore(harness: harness, enrollmentService: fakeService)
        let initialPresentationID = shellStore.enrollmentPresentationID

        let ignoredURLs = [
            URL(string: "observe://github/callback?code=oauth_code&state=csrf_state")!,
            URL(string: "observe://alerts/slow-tick")!,
            URL(string: "https://observe.example.com/enroll?code=abc")!,
            URL(string: "mailto:ops@example.com")!,
        ]

        for url in ignoredURLs {
            #expect(!PendingEnrollmentDeepLink.isEnrollmentURL(url))
            #expect(!shellStore.handleIncomingURL(url))
        }

        #expect(shellStore.rootRoute == .mainShell(activeServerID: prodID))
        #expect(!shellStore.isPresentingAddServerSheet)
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
        #expect(shellStore.enrollmentPresentationID == initialPresentationID)
        #expect(fakeService.recordedClaims.isEmpty)
    }

    @Test("Rejects malformed and insecure observe://enroll links with clear error and no secret leak")
    @MainActor
    func rejectsMalformedAndInsecureEnrollmentLinksSafely() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let fakeService = FakeEnrollmentService.empty()
        let shellStore = makeShellStore(harness: harness, enrollmentService: fakeService)
        let sensitiveCode = "DO-NOT-LEAK-987654"

        let invalidLinks: [(URL, EnrollmentQRPayloadError)] = [
            (
                URL(string: "observe://enroll")!,
                .missingServerURL
            ),
            (
                URL(string: "observe://enroll?url=http%3A%2F%2Fobserve.example.com&code=\(sensitiveCode)")!,
                .invalidServerURL(.insecureSchemeForEnrollment)
            ),
            (
                URL(string: "observe://enroll?url=https%3A%2F%2Fobserve.lhr&code=\(sensitiveCode)&fp=bad")!,
                .invalidFingerprint(reason: "expected a SHA-256 hex digest (sha256:<64 hex characters>).")
            ),
            (
                URL(string: "observe://enroll?url=https%3A%2F%2Fobserve.lhr")!,
                .missingCode
            ),
            (
                URL(string: "observe://enroll/extra?url=https%3A%2F%2Fobserve.lhr&code=\(sensitiveCode)")!,
                .malformedPayload(reason: "unexpected path '/extra'.")
            ),
        ]

        for (url, expectedError) in invalidLinks {
            #expect(shellStore.handleIncomingURL(url))
            let pending = try #require(shellStore.pendingDeepLinkEnrollment)
            #expect(pending == .invalid(expectedError))
            #expect(!pending.description.contains(sensitiveCode))
            #expect(!pending.debugDescription.contains(sensitiveCode))

            let store = shellStore.makeEnrollmentStore()
            #expect(store.step == .linkConfirmation)
            #expect(store.scannedPayload == nil)
            #expect(store.qrParseError == expectedError)
            #expect(!store.canClaimScannedPayload)
            #expect(!(store.qrParseError?.localizedDescription.contains(sensitiveCode) ?? false))
        }

        #expect(fakeService.recordedClaims.isEmpty)
    }

    @Test("Manual add-server presentation clears any stale deep link and opens scanner")
    @MainActor
    func manualAddServerClearsStaleDeepLink() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        let shellStore = makeShellStore(harness: harness, enrollmentService: FakeEnrollmentService.empty())

        #expect(shellStore.handleIncomingURL(Self.validPinnedURL))
        #expect(shellStore.pendingDeepLinkEnrollment != nil)

        shellStore.presentAddServerSheet()
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
        let store = shellStore.makeEnrollmentStore()
        #expect(store.step == EnrollmentStore.defaultInitialStep)
        #expect(store.scannedPayload == nil)
    }
}

extension EnrollmentDeepLinkTests {
    @MainActor
    private func makeFirstRunShellStore(
        harness: ShellTestHarness,
        enrollmentService: FakeEnrollmentService
    ) -> ObserveAppShellStore {
        #if os(iOS)
            return makeShellStore(
                harness: harness,
                enrollmentService: enrollmentService,
                cameraProvider: EnrollmentStubCameraProvider(initialStatus: .notDetermined, requestResult: true)
            )
        #else
            return makeShellStore(harness: harness, enrollmentService: enrollmentService)
        #endif
    }

    #if os(iOS)
        @MainActor
        private func makeShellStore(
            harness: ShellTestHarness,
            enrollmentService: FakeEnrollmentService,
            cameraProvider: EnrollmentStubCameraProvider = EnrollmentStubCameraProvider(initialStatus: .denied)
        ) -> ObserveAppShellStore {
            ObserveAppShellStore(
                profileStore: harness.profileStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: enrollmentService),
                cameraAuthorizationProvider: cameraProvider,
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: harness.userDefaults
            )
        }
    #else
        @MainActor
        private func makeShellStore(
            harness: ShellTestHarness,
            enrollmentService: FakeEnrollmentService
        ) -> ObserveAppShellStore {
            ObserveAppShellStore(
                profileStore: harness.profileStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: enrollmentService),
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: harness.userDefaults
            )
        }
    #endif
}

extension EnrollmentDeepLinkTests {
    @Test("Accepts observe://open widget deep link without mutating shell or enrollment state")
    @MainActor
    func acceptsWidgetOpenURLWithoutOpeningEnrollment() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        let fakeService = FakeEnrollmentService.empty()
        let shellStore = makeShellStore(harness: harness, enrollmentService: fakeService)
        let initialPresentationID = shellStore.enrollmentPresentationID

        let openURL = try #require(URL(string: "observe://open"))
        #expect(shellStore.handleIncomingURL(openURL))
        #expect(shellStore.rootRoute == .mainShell(activeServerID: prodID))
        #expect(!shellStore.isPresentingAddServerSheet)
        #expect(shellStore.pendingDeepLinkEnrollment == nil)
        #expect(shellStore.enrollmentPresentationID == initialPresentationID)
        #expect(fakeService.recordedClaims.isEmpty)
    }
}
