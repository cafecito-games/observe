// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("App Shell Store — Launch Routing & Server Switching")
struct ObserveAppShellStoreTests {
    @Test("Launches synchronously into enrolment when no server is stored")
    @MainActor
    func launchesToEnrollmentWhenNoServerStored() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let store = harness.makeShellStore()
        #expect(store.rootRoute == .enrollment(notice: nil))
        #expect(store.enrolledProfiles.isEmpty)
        #expect(store.activeServer == nil)
        #expect(store.activeServices == nil)
        #expect(!store.canCancelRootEnrollment)

        #if os(iOS)
            let rootView = ObserveRootView(
                modelContainer: harness.modelContainer,
                credentialStore: harness.credentialStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
                userDefaults: harness.userDefaults
            )
        #else
            let rootView = ObserveRootView(
                modelContainer: harness.modelContainer,
                credentialStore: harness.credentialStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                userDefaults: harness.userDefaults
            )
        #endif
        #expect(rootView.isStorageAvailable)
        #expect(rootView.initialRootRoute == .enrollment(notice: nil))
    }

    @Test("Launches synchronously into five-tab shell when a server is stored")
    @MainActor
    func launchesToMainShellWhenServerStored() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(store.activeServices != nil)
        #expect(store.enrolledProfiles.count == 1)

        let created = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(created.profileID == prodID)
        #expect(created.baseURL == ShellTestHarness.prodURL)
        #expect(created.token == "obs_dev_prod_token_1111111111")
        #expect(created.pinnedFingerprint == EnrollmentTestFixtures.prodFingerprintHex)

        #if os(iOS)
            let rootView = ObserveRootView(
                modelContainer: harness.modelContainer,
                credentialStore: harness.credentialStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
                userDefaults: harness.userDefaults
            )
        #else
            let rootView = ObserveRootView(
                modelContainer: harness.modelContainer,
                credentialStore: harness.credentialStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: { harness.localDashboardRepository },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                userDefaults: harness.userDefaults
            )
        #endif
        #expect(rootView.isStorageAvailable)
        #expect(rootView.initialRootRoute == .mainShell(activeServerID: prodID))
    }

    @Test("Launches into enrolment with explanation when Keychain credentials are missing")
    @MainActor
    func launchesToEnrollmentWhenCredentialsMissing() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        try harness.credentialStore.deleteCredentials(forProfileID: prodID)

        let store = harness.makeShellStore()
        guard case .enrollment(let notice) = store.rootRoute else {
            Issue.record("Expected enrolment route when Keychain credentials are missing")
            return
        }
        #expect(notice == .credentialsMissing(serverName: "prod", serverURL: ShellTestHarness.prodURL))
        #expect(notice?.guidance.requiresReenrollment == true)
        #expect(!store.canCancelRootEnrollment)
        #expect(store.activeServer == nil)
        #expect(store.activeServices == nil)

        // Cancel is a no-op when no profile has loadable credentials.
        await store.cancelRootEnrollmentIfPossible()
        #expect(store.rootRoute == .enrollment(notice: notice))
    }

    @Test("Cancel from missing-credentials enrolment skips credential-less active profile and selects viable server")
    @MainActor
    func cancelFromMissingCredentialsSelectsViableFallbackServer() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )
        try harness.credentialStore.deleteCredentials(forProfileID: prodID)

        let store = harness.makeShellStore()
        #expect(
            store.rootRoute
                == .enrollment(notice: .credentialsMissing(serverName: "prod", serverURL: ShellTestHarness.prodURL))
        )
        #expect(store.canCancelRootEnrollment)

        await store.cancelRootEnrollmentIfPossible()
        #expect(store.rootRoute == .mainShell(activeServerID: stagingID))
        #expect(store.activeServer?.id == stagingID)
        #expect(try harness.profileStore.activeProfile()?.id == stagingID)
    }

    @Test("Switching servers updates active profile, resets all five stacks, and invalidates caches")
    @MainActor
    func switchingServersResetsStacksAndInvalidatesCaches() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )

        let store = harness.makeShellStore()
        let initialToken = store.serverSessionToken
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        harness.populateAllStacks(on: store.router)

        // Switching to the already-active server is a clean no-op.
        await store.switchServer(to: prodID)
        #expect(store.router.hasAnyPushedRoutes)
        #expect(prodSession.fakes.alerts.invalidateCacheCallCount == 0)

        // Switching to staging resets all 5 stacks and invalidates all 7 cached services on prod.
        await store.switchServer(to: stagingID)

        #expect(store.rootRoute == .mainShell(activeServerID: stagingID))
        #expect(store.activeServer?.id == stagingID)
        #expect(store.serverSessionToken != initialToken)
        #expect(!store.router.hasAnyPushedRoutes)
        #expect(try harness.profileStore.activeProfile()?.id == stagingID)
        #expect(prodSession.allReadServiceInvalidationCounts() == Array(repeating: 1, count: 7))
        #expect(prodSession.teardownCount == 1)

        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.profileID == stagingID)
        #expect(stagingSession.baseURL == ShellTestHarness.stagingURL)
        #expect(stagingSession.token == "obs_dev_stag_token_2222222222")
        #expect(stagingSession.pinnedFingerprint == EnrollmentTestFixtures.stagingFingerprintHex)
        #expect(stagingSession.allReadServiceInvalidationCounts() == Array(repeating: 0, count: 7))
    }

    @Test("Adding a second server from switcher completes modal sheet and switches cleanly to new server")
    @MainActor
    func addSecondServerSheetCompletesAndActivatesNewServer() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        store.router.openAlertDetail(ruleID: "rule-1", timeRange: .last1Hour)

        store.presentAddServerSheet()
        #expect(store.isPresentingAddServerSheet)

        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: true
        )
        let summary = EnrolledServerSummary(
            profileID: stagingID,
            serverName: "staging",
            serverURL: ShellTestHarness.stagingURL,
            deviceID: "dev_staging",
            deviceDisplayName: "iPhone",
            tokenPrefix: "obs_dev_stag…",
            pinnedFingerprint: CertificateFingerprint(rawValue: EnrollmentTestFixtures.stagingFingerprintHex),
            grants: [.query, .issueStatus],
            createdAt: Date(timeIntervalSince1970: 1_765_200_120),
            expiresAt: nil,
            isManualEntry: false
        )

        await store.handleEnrollmentCompleted(summary)

        #expect(!store.isPresentingAddServerSheet)
        #expect(store.rootRoute == .mainShell(activeServerID: stagingID))
        #expect(store.activeServer?.id == stagingID)
        #expect(store.enrolledProfiles.map(\.id) == [prodID, stagingID])
        #expect(!store.router.hasAnyPushedRoutes)
        #expect(prodSession.fakes.alerts.invalidateCacheCallCount == 1)
    }

    @Test("Compact and regular horizontal size classes resolve to TabView and NavigationSplitView")
    func adaptiveLayoutModeResolution() {
        #if os(macOS)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .compact) == .regularSplitView)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .regular) == .regularSplitView)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: nil) == .regularSplitView)
        #else
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .compact) == .compactTabs)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: .regular) == .regularSplitView)
            #expect(ObserveShellLayoutMode.resolve(horizontalSizeClass: nil) == .compactTabs)
        #endif
    }
}
