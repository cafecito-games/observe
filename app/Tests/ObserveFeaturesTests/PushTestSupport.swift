// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData

@MainActor
internal final class PushShellHarness {
    nonisolated static let prodURL = URL(string: "https://prod.observe.example.com:8081")!
    nonisolated static let stagingURL = URL(string: "https://staging.observe.example.com:8443")!
    nonisolated static let windowFrom = Date(timeIntervalSince1970: 1_788_026_400)
    nonisolated static let windowTo = Date(timeIntervalSince1970: 1_788_027_300)

    let modelContainer: ModelContainer
    let credentialStore: any CredentialStore
    let profileStore: ServerProfileStore
    let sessionFactory: RecordingServiceSessionFactory
    let localDashboardRepository: InMemoryLocalDashboardRepository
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
        self.localDashboardRepository = InMemoryLocalDashboardRepository()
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
        let repository = localDashboardRepository
        #if os(iOS)
            return ObserveAppShellStore(
                profileStore: profileStore,
                serviceSessionFactory: sessionFactory,
                localDashboardRepositoryProvider: { repository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
                pushNotificationCenter: notificationCenter,
                remoteNotificationRegistrar: remoteRegistrar,
                pushEnvironment: pushEnvironment,
                pushBridge: pushBridge,
                userDefaults: userDefaults
            )
        #else
            return ObserveAppShellStore(
                profileStore: profileStore,
                serviceSessionFactory: sessionFactory,
                localDashboardRepositoryProvider: { repository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                pushNotificationCenter: notificationCenter,
                remoteNotificationRegistrar: remoteRegistrar,
                pushEnvironment: pushEnvironment,
                pushBridge: pushBridge,
                userDefaults: userDefaults
            )
        #endif
    }

    static func makeFiringPayload(
        ruleID: String = "game-server/api.latency.p99",
        state: String = "firing",
        serverID: String? = nil,
        serverURL: URL? = nil
    ) -> [AnyHashable: Any] {
        var observe: [String: Any] = [
            "rule_id": ruleID,
            "rule_name": "api.latency.p99",
            "state": state,
            "severity": "critical",
            "project": "game-server",
            "group_key": "region=us-east-1",
            "value": 1284.0,
            "threshold": 500.0,
            "operator": ">",
            "fired_at": "2026-08-29T18:10:00Z",
            "window_from": "2026-08-29T18:00:00Z",
            "window_to": "2026-08-29T18:15:00Z",
        ]
        if let serverID {
            observe["server_id"] = serverID
        }
        if let serverURL {
            observe["server_url"] = serverURL.absoluteString
        }
        return [
            "aps": [
                "alert": [
                    "title": "[CRITICAL] FIRING · api.latency.p99",
                    "body": "game-server · 1284 > 500",
                ],
                "sound": "default",
            ],
            "observe": observe,
        ]
    }
}
