// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("App Shell Store — Auth Verification & Forbidden Isolation")
struct ObserveAppShellAuthVerificationTests {
    @Test(
        "HTTP 403 Forbidden never deletes an enrolled profile while confirmed HTTP 401 revokes and routes to enrolment"
    )
    @MainActor
    func forbiddenPreservesProfileWhileUnauthorizedRevokes() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))

        await store.handleReenrollmentRequired(
            for: prodID,
            error: .unauthorized(statusCode: 403, message: "forbidden: missing required device grant")
        )

        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(store.enrolledProfiles.map(\.id) == [prodID])
        #expect(try harness.profileStore.loadCredentials(forProfileID: prodID) != nil)
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 0)

        prodSession.fakes.system.setProjectsResponse(
            .failure(.unauthorized(statusCode: 401, message: "unauthorized"))
        )

        await store.handleReenrollmentRequired(
            for: prodID,
            error: .unauthorized(statusCode: 401, message: "token revoked")
        )

        guard case .enrollment(let notice) = store.rootRoute else {
            Issue.record("Expected enrolment route after confirmed 401 unauthorized")
            return
        }
        #expect(
            notice
                == .tokenRevoked(
                    serverName: "prod",
                    serverURL: ShellTestHarness.prodURL,
                    reason: "token revoked"
                )
        )
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 1)
        #expect(store.activeServer == nil)
        #expect(store.enrolledProfiles.isEmpty)
        #expect(try harness.profileStore.loadCredentials(forProfileID: prodID) == nil)
    }

    @Test("Spurious HTTP 401 preserves profile when baseline GET /v1/projects auth succeeds or is inconclusive")
    @MainActor
    func spuriousUnauthorizedPreservesProfileWhenBaselineAuthSucceeds() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))

        // Older Observe servers return 401 on unmatched newer endpoints for device tokens while
        // baseline GET /v1/projects succeeds; the profile must remain intact.
        prodSession.fakes.system.setProjectsResponse(.success([]))
        await store.handleReenrollmentRequired(
            for: prodID,
            error: .unauthorized(statusCode: 401, message: "unauthorized")
        )

        #expect(prodSession.fakes.system.invalidateCacheCallCount == 1)
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 1)
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(store.enrolledProfiles.map(\.id) == [prodID])
        #expect(try harness.profileStore.loadCredentials(forProfileID: prodID) != nil)

        // A transient transport failure during the verification probe must not wipe the profile.
        prodSession.fakes.system.setProjectsResponse(
            .failure(.unreachable(message: "temporary network drop"))
        )
        await store.handleReenrollmentRequired(
            for: prodID,
            error: .unauthorized(statusCode: 401, message: "unauthorized")
        )

        #expect(prodSession.fakes.system.invalidateCacheCallCount == 2)
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 2)
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(try harness.profileStore.loadCredentials(forProfileID: prodID) != nil)
    }

    @Test("HTTP 403 on push registration records an error without revoking the enrolled server")
    @MainActor
    func forbiddenPushRegistrationDoesNotRevokeProfile() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        prodSession.fakes.push.setRegisterResponse(
            .failure(.unauthorized(statusCode: 403, message: "forbidden: missing required device grant"))
        )

        await store.pushCoordinator.handleDeviceToken(Data([0xAA, 0xBB, 0xCC, 0xDD]))

        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(!store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(store.pushCoordinator.lastErrorMessage?.localizedCaseInsensitiveContains("forbidden") == true)
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 0)
    }

    @Test("Spurious push 401 records registration diagnostic when baseline GET /v1/projects auth succeeds")
    @MainActor
    func spuriousPushUnauthorizedPreservesProfileAndRecordsDiagnostic() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "static-query-token",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        prodSession.fakes.push.setRegisterResponse(
            .failure(.unauthorized(statusCode: 401, message: "device token required"))
        )
        prodSession.fakes.system.setProjectsResponse(.success([]))

        await store.pushCoordinator.handleDeviceToken(Data([0x11, 0x22, 0x33, 0x44]))
        await store.awaitPendingReenrollmentHandling()

        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(!store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(
            store.pushCoordinator.lastErrorMessage?.localizedCaseInsensitiveContains("device token required") == true
        )
        #expect(prodSession.fakes.system.fetchProjectsCallCount == 1)
    }
}
