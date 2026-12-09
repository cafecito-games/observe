// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveFeatures
import ObserveTestKit
import Testing

@Suite("App Shell Store — Server Removal")
struct ObserveAppShellServerRemovalTests {
    @Test("Removing an inactive server deletes its profile and credentials without disturbing the active session")
    @MainActor
    func removingInactiveServerKeepsActiveSession() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "Production",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "Staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)

        try await store.removeServer(id: stagingID)

        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(store.enrolledProfiles.map(\.id) == [prodID])
        #expect(harness.sessionFactory.recordedSessions.count == 1)
        #expect(prodSession.teardownCount == 0)
        #expect(try harness.profileStore.fetchSnapshots().map(\.id) == [prodID])
        #expect(try harness.credentialStore.loadCredentials(forProfileID: stagingID) == nil)
    }

    @Test("Removing the active server switches to a viable remaining server and resets navigation")
    @MainActor
    func removingActiveServerSwitchesToFallback() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "Production",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "Staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        harness.populateAllStacks(on: store.router)

        try await store.removeServer(id: prodID)

        #expect(store.rootRoute == .mainShell(activeServerID: stagingID))
        #expect(store.activeServer?.id == stagingID)
        #expect(store.enrolledProfiles.map(\.id) == [stagingID])
        #expect(!store.router.hasAnyPushedRoutes)
        #expect(try harness.profileStore.activeProfile()?.id == stagingID)
        #expect(try harness.credentialStore.loadCredentials(forProfileID: prodID) == nil)
        #expect(prodSession.allReadServiceInvalidationCounts() == Array(repeating: 1, count: 7))
        #expect(prodSession.teardownCount == 1)

        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.profileID == stagingID)
    }

    @Test("Removing the last server clears local credentials and returns to enrolment")
    @MainActor
    func removingLastServerReturnsToEnrollment() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "Production",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)

        try await store.removeServer(id: prodID)

        #expect(store.rootRoute == .enrollment(notice: nil))
        #expect(store.enrolledProfiles.isEmpty)
        #expect(store.activeServer == nil)
        #expect(store.activeServices == nil)
        #expect(!store.canCancelRootEnrollment)
        #expect(try harness.credentialStore.loadCredentials(forProfileID: prodID) == nil)
        #expect(prodSession.allReadServiceInvalidationCounts() == Array(repeating: 1, count: 7))
        #expect(prodSession.teardownCount == 1)
    }
}
