// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import SwiftUI
import Testing
import UserNotifications

@Suite("Push Notifications — Permission, Registration, Rotation & Withdrawal")
struct PushNotificationLifecycleTests {
    private static let prodURL = URL(string: "https://prod.observe.example.com:8081")!
    private static let stagingURL = URL(string: "https://staging.observe.example.com:8443")!

    @Test("Never prompts for notification permission before enrolment, then prompts after enrolment completes")
    @MainActor
    func promptsOnlyAfterEnrollmentCompletes() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .notDetermined, grantOnRequest: true)
        defer { harness.cleanup() }

        let store = harness.makeShellStore()
        #expect(store.rootRoute == .enrollment(notice: nil))
        #expect(!store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 0)
        #expect(harness.remoteRegistrar.registerCallCount == 0)

        // Foreground sync while unenrolled must not prompt or register.
        await store.handleSceneDidBecomeActive()
        #expect(!store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 0)
        #expect(harness.remoteRegistrar.registerCallCount == 0)

        // Complete enrolment -> contextual post-enrolment prompt appears, without invoking system prompt yet.
        let summary = try harness.enrollAndBuildSummary(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        await store.handleEnrollmentCompleted(summary)

        #expect(store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 0)

        // User accepts contextual prompt -> system permission requested, remote notifications registered.
        await store.pushCoordinator.requestNotificationPermission()

        #expect(!store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(store.pushCoordinator.authorizationStatus == .authorized)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 1)
        #expect(
            harness.notificationCenter.recordedRequestedOptions
                == [PushNotificationCoordinator.requestedAuthorizationOptions]
        )
        #expect(harness.remoteRegistrar.registerCallCount == 1)

        // APNs returns device token -> posted to POST /v1/devices/push in lowercase hex with environment.
        let tokenData = Data([0xDE, 0xAD, 0xBE, 0xEF, 0x01, 0x23])
        await store.pushCoordinator.handleDeviceToken(tokenData)

        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(
            prodSession.fakes.push.recordedRegisterRequests == [
                FakePushRegistrationService.RegisterRequest(token: "deadbeef0123", environment: .production)
            ]
        )
        #expect(store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(store.pushCoordinator.activeRegistrationEnvironment == .production)
    }

    @Test("Dismissing post-enrolment prompt with Not now avoids system prompt and does not re-prompt")
    @MainActor
    func dismissingPermissionPromptRemembersChoice() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .notDetermined)
        defer { harness.cleanup() }

        let store = harness.makeShellStore()
        let firstSummary = try harness.enrollAndBuildSummary(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        await store.handleEnrollmentCompleted(firstSummary)
        #expect(store.pushCoordinator.isPresentingPermissionPrompt)

        store.pushCoordinator.dismissPermissionPrompt()
        #expect(!store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 0)

        let secondSummary = try harness.enrollAndBuildSummary(
            displayName: "staging",
            url: Self.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex
        )
        await store.handleEnrollmentCompleted(secondSummary)
        #expect(!store.pushCoordinator.isPresentingPermissionPrompt)
        #expect(harness.notificationCenter.requestAuthorizationCallCount == 0)
    }

    @Test(
        "Deduplicates unchanged APNs tokens, re-registers on rotation and server switch, and avoids raw token storage")
    @MainActor
    func registersDeduplicatesRotatesAndSwitchesServers() async throws {
        let harness = try PushShellHarness(
            initialAuthorizationStatus: .authorized,
            pushEnvironment: .sandbox
        )
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: Self.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(prodSession.profileID == prodID)

        let firstToken = Data([0xAA, 0xBB, 0xCC, 0x01])
        let rotatedToken = Data([0xAA, 0xBB, 0xCC, 0x02])

        // First registration posts once.
        await store.pushCoordinator.handleDeviceToken(firstToken)
        #expect(
            prodSession.fakes.push.recordedRegisterRequests == [
                FakePushRegistrationService.RegisterRequest(token: "aabbcc01", environment: .sandbox)
            ]
        )

        // Repeating the identical token does not trigger a redundant POST.
        await store.pushCoordinator.handleDeviceToken(firstToken)
        #expect(prodSession.fakes.push.registerPushTokenCallCount == 1)

        // Verify UserDefaults never stores the raw APNs token in plaintext.
        let storedBlob = harness.userDefaults.data(forKey: ObservePushPreferencesKeys.registrationRecords)
        let storedText = storedBlob.flatMap { String(data: $0, encoding: .utf8) } ?? ""
        #expect(!storedText.contains("aabbcc01"))

        // Token rotation immediately re-posts the new hex token.
        await store.pushCoordinator.handleDeviceToken(rotatedToken)
        #expect(
            prodSession.fakes.push.recordedRegisterRequests == [
                FakePushRegistrationService.RegisterRequest(token: "aabbcc01", environment: .sandbox),
                FakePushRegistrationService.RegisterRequest(token: "aabbcc02", environment: .sandbox),
            ]
        )

        // Switching to staging immediately registers the current APNs token on staging.
        await store.switchServer(to: stagingID)
        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.profileID == stagingID)
        #expect(
            stagingSession.fakes.push.recordedRegisterRequests == [
                FakePushRegistrationService.RegisterRequest(token: "aabbcc02", environment: .sandbox)
            ]
        )
    }

    @Test("Withdrawing notification permission clears tokens server-side and retries after transient failure")
    @MainActor
    func withdrawingPermissionClearsTokensAndHandlesReenable() async throws {
        let harness = try PushShellHarness(
            initialAuthorizationStatus: .authorized,
            pushEnvironment: .production
        )
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: Self.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )

        let store = harness.makeShellStore()
        let tokenData = Data([0x10, 0x20, 0x30, 0x40])
        await store.pushCoordinator.handleDeviceToken(tokenData)
        await store.switchServer(to: stagingID)
        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.fakes.push.registerPushTokenCallCount == 1)

        // Simulate transient server error on first withdrawal attempt for active server.
        stagingSession.fakes.push.enqueueClearResponse(
            .failure(.unreachable(message: "server offline"))
        )
        harness.notificationCenter.setStatus(.denied)
        await store.handleSceneDidBecomeActive()

        #expect(store.pushCoordinator.isPermissionDenied)
        #expect(stagingSession.fakes.push.clearPushTokenCallCount == 1)
        #expect(store.pushCoordinator.lastErrorMessage != nil)
        // Non-active server (prod) was cleared via transient session.
        let transientProdSession = harness.sessionFactory.recordedSessions.last { $0.profileID == prodID }
        #expect(transientProdSession?.fakes.push.clearPushTokenCallCount == 1)
        #expect(transientProdSession?.teardownCount == 1)

        // Next foreground retries clearing the active server and succeeds cleanly.
        await store.handleSceneDidBecomeActive()
        #expect(stagingSession.fakes.push.clearPushTokenCallCount == 2)
        #expect(!store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(store.pushCoordinator.lastClearedForWithdrawal)
        #expect(store.pushCoordinator.lastErrorMessage == nil)

        // Subsequent foreground syncs while still denied do not spam redundant DELETE calls.
        await store.handleSceneDidBecomeActive()
        #expect(stagingSession.fakes.push.clearPushTokenCallCount == 2)

        // Re-enabling permission in iOS Settings triggers re-registration on foreground.
        harness.notificationCenter.setStatus(.authorized)
        await store.handleSceneDidBecomeActive()
        #expect(!store.pushCoordinator.isPermissionDenied)
        #expect(store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(stagingSession.fakes.push.registerPushTokenCallCount == 2)
    }

    @Test("Permission-denied state surfaces settings view and opens iOS Settings")
    @MainActor
    func permissionDeniedSettingsStateAndViewInstantiation() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .denied)
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        await store.handleSceneDidBecomeActive()

        #expect(store.pushCoordinator.isPermissionDenied)
        store.presentNotificationSettings()
        #expect(store.pushCoordinator.isPresentingNotificationSettings)

        let opened = await store.pushCoordinator.openSystemNotificationSettings()
        #expect(opened)
        #expect(harness.remoteRegistrar.openSettingsCallCount == 1)

        #expect(
            String(describing: type(of: PushPermissionPromptView(coordinator: store.pushCoordinator)))
                == "PushPermissionPromptView"
        )
        #expect(
            String(
                describing: type(
                    of: PushNotificationSettingsView(
                        coordinator: store.pushCoordinator,
                        activeServerName: store.activeServer?.displayName
                    )
                )
            ) == "PushNotificationSettingsView"
        )

        store.dismissNotificationSettings()
        #expect(!store.pushCoordinator.isPresentingNotificationSettings)
    }
}

@MainActor
internal final class PushShellHarness {
    let modelContainer: ModelContainer
    let credentialStore: any CredentialStore
    let profileStore: ServerProfileStore
    let sessionFactory: RecordingServiceSessionFactory
    let notificationCenter: FakePushNotificationCenter
    let remoteRegistrar: FakeRemoteNotificationRegistrar
    let pushBridge: ObservePushBridge
    let pushEnvironment: PushEnvironment
    let userDefaults: UserDefaults
    private let suiteName: String

    init(
        credentialStore: any CredentialStore = InMemoryCredentialStore(),
        initialAuthorizationStatus: PushAuthorizationStatus = .notDetermined,
        grantOnRequest: Bool = true,
        pushEnvironment: PushEnvironment = .production
    ) throws {
        self.modelContainer = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        self.credentialStore = credentialStore
        self.profileStore = ServerProfileStore(
            modelContainer: modelContainer,
            credentialStore: credentialStore
        )
        self.sessionFactory = RecordingServiceSessionFactory()
        self.notificationCenter = FakePushNotificationCenter(
            initialStatus: initialAuthorizationStatus,
            grantOnRequest: grantOnRequest
        )
        self.remoteRegistrar = FakeRemoteNotificationRegistrar()
        self.pushBridge = ObservePushBridge()
        self.pushEnvironment = pushEnvironment
        self.suiteName = "games.cafecito.platform.observe.push.tests.\(UUID().uuidString)"
        self.userDefaults = UserDefaults(suiteName: suiteName)!
    }

    func cleanup() {
        userDefaults.removePersistentDomain(forName: suiteName)
    }

    @discardableResult
    func enrollServer(
        profileID: String = UUID().uuidString,
        displayName: String,
        url: URL,
        token: String,
        fingerprintHex: String,
        grants: [DeviceGrant] = [.query, .issueStatus, .alertPush],
        activate: Bool = true
    ) throws -> String {
        let registration = EnrolledServerRegistration(
            profileID: profileID,
            displayName: displayName,
            serverURL: url,
            deviceID: "dev_\(displayName)",
            deviceDisplayName: "On-Call iPhone",
            token: token,
            pinnedFingerprint: CertificateFingerprint(rawValue: fingerprintHex),
            grants: grants,
            createdAt: Date(timeIntervalSince1970: 1_765_200_000),
            activate: activate
        )
        let profile = try profileStore.saveEnrolledServer(registration)
        return profile.id
    }

    func enrollAndBuildSummary(
        displayName: String,
        url: URL,
        token: String,
        fingerprintHex: String
    ) throws -> EnrolledServerSummary {
        let profileID = try enrollServer(
            displayName: displayName,
            url: url,
            token: token,
            fingerprintHex: fingerprintHex,
            activate: true
        )
        return EnrolledServerSummary(
            profileID: profileID,
            serverName: displayName,
            serverURL: url,
            deviceID: "dev_\(displayName)",
            deviceDisplayName: "On-Call iPhone",
            tokenPrefix: ObserveTokenRedactor.displayPrefix(for: token),
            pinnedFingerprint: CertificateFingerprint(rawValue: fingerprintHex),
            grants: [.query, .issueStatus, .alertPush],
            createdAt: Date(timeIntervalSince1970: 1_765_200_000),
            expiresAt: nil,
            isManualEntry: false
        )
    }

    func makeShellStore() -> ObserveAppShellStore {
        ObserveAppShellStore(
            profileStore: profileStore,
            serviceSessionFactory: sessionFactory,
            enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
            cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
            pushNotificationCenter: notificationCenter,
            remoteNotificationRegistrar: remoteRegistrar,
            pushEnvironment: pushEnvironment,
            pushBridge: pushBridge,
            userDefaults: userDefaults
        )
    }
}
