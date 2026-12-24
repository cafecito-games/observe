// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData

@MainActor
internal final class ShellTestHarness {
    static let prodURL = URL(string: "https://prod.observe.example.com:8081")!
    static let stagingURL = URL(string: "https://staging.observe.example.com:8443")!

    let modelContainer: ModelContainer
    let credentialStore: InMemoryCredentialStore
    let profileStore: ServerProfileStore
    let sessionFactory: RecordingServiceSessionFactory
    let localDashboardRepository: InMemoryLocalDashboardRepository
    let userDefaults: UserDefaults
    private let suiteName: String

    init() throws {
        self.modelContainer = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        self.credentialStore = InMemoryCredentialStore()
        self.profileStore = ServerProfileStore(
            modelContainer: modelContainer,
            credentialStore: credentialStore
        )
        self.sessionFactory = RecordingServiceSessionFactory()
        self.localDashboardRepository = InMemoryLocalDashboardRepository()
        self.suiteName = "games.cafecito.platform.observe.tests.\(UUID().uuidString)"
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
            grants: [.query, .issueStatus, .alertPush],
            createdAt: Date(timeIntervalSince1970: 1_765_200_000),
            activate: activate
        )
        let profile = try profileStore.saveEnrolledServer(registration)
        return profile.id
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
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: userDefaults
            )
        #else
            return ObserveAppShellStore(
                profileStore: profileStore,
                serviceSessionFactory: sessionFactory,
                localDashboardRepositoryProvider: { repository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: userDefaults
            )
        #endif
    }

    func populateAllStacks(on router: AppRouter) {
        router.openAlertDetail(ruleID: "api.latency.p99", timeRange: .last1Hour)
        router.openIssueDetail(groupID: "grp-1", timeRange: .last1Hour)
        router.openScopedLogs(LogScope(timeRange: .last1Hour, service: "checkout-api"))
        router.openMetricsQuery(metricName: "cpu.load", timeRange: .last1Hour)
        router.openTrace(traceID: "trace-1", timeRange: .last1Hour)
    }
}

internal final class RecordedSession: @unchecked Sendable {
    let profileID: String
    let baseURL: URL
    let token: String
    let pinnedFingerprint: String?
    let fakes: FakeObserveServices
    private let lock = NSLock()
    private var teardownCalls: Int = 0

    var teardownCount: Int {
        lock.withLock { teardownCalls }
    }

    init(
        profileID: String,
        baseURL: URL,
        token: String,
        pinnedFingerprint: String?,
        fakes: FakeObserveServices
    ) {
        self.profileID = profileID
        self.baseURL = baseURL
        self.token = token
        self.pinnedFingerprint = pinnedFingerprint
        self.fakes = fakes
    }

    func recordTeardown() {
        lock.withLock {
            teardownCalls += 1
        }
    }

    func allReadServiceInvalidationCounts() -> [Int] {
        [
            fakes.alerts.invalidateCacheCallCount,
            fakes.issues.invalidateCacheCallCount,
            fakes.logs.invalidateCacheCallCount,
            fakes.metrics.invalidateCacheCallCount,
            fakes.traces.invalidateCacheCallCount,
            fakes.sessions.invalidateCacheCallCount,
            fakes.system.invalidateCacheCallCount,
        ]
    }
}

internal final class RecordingServiceSessionFactory: ObserveServiceSessionFactory, @unchecked Sendable {
    private let lock = NSLock()
    private var sessions: [RecordedSession] = []
    private var configureSession: (@Sendable (ServerProfileSnapshot, FakeObserveServices) -> Void)?

    var recordedSessions: [RecordedSession] {
        lock.withLock { sessions }
    }

    func setSessionConfigurator(
        _ configurator: (@Sendable (ServerProfileSnapshot, FakeObserveServices) -> Void)?
    ) {
        lock.withLock {
            configureSession = configurator
        }
    }

    func makeSession(
        for profile: ServerProfileSnapshot,
        credentials: ServerCredentials
    ) -> ObserveServiceSession {
        let fakes = FakeObserveServices()
        let configurator = lock.withLock { configureSession }
        configurator?(profile, fakes)
        let record = RecordedSession(
            profileID: profile.id,
            baseURL: profile.baseURL,
            token: credentials.token,
            pinnedFingerprint: (credentials.pinnedFingerprint ?? profile.pinnedFingerprint)?.canonicalString,
            fakes: fakes
        )
        lock.withLock {
            sessions.append(record)
        }
        return ObserveServiceSession(
            serverID: profile.id,
            container: fakes.container,
            onInvalidate: {
                record.recordTeardown()
            }
        )
    }
}
