// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Push Notifications — Sync Serialization & Multi-Server Disambiguation")
struct PushConcurrencyAndMultiServerTests {
    @Test("Authorized refresh arriving while withdrawal DELETE is in flight re-registers after DELETE completes")
    @MainActor
    func authorizedRefreshDuringInFlightDeleteReRegistersCleanly() async throws {
        let harness = try PushShellHarness(
            initialAuthorizationStatus: .authorized,
            pushEnvironment: .production
        )
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: PushShellHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        await store.pushCoordinator.handleDeviceToken(Data([0xAA, 0xBB, 0xCC, 0xDD]))
        #expect(prodSession.fakes.push.registerPushTokenCallCount == 1)

        let deleteGate = FakeSuspensionGate()
        prodSession.fakes.push.setClearHandler {
            try await deleteGate.wait()
            return DevicePushRegistrationStatus(deviceID: "dev_prod", isRegistered: false)
        }

        harness.notificationCenter.setStatus(.denied)
        let withdrawalTask = Task { await store.handleSceneDidBecomeActive() }
        await deleteGate.waitUntilArrivals()

        harness.notificationCenter.setStatus(.authorized)
        let reenableTask = Task { await store.handleSceneDidBecomeActive() }

        deleteGate.open()
        await withdrawalTask.value
        await reenableTask.value

        #expect(prodSession.fakes.push.clearPushTokenCallCount == 1)
        #expect(prodSession.fakes.push.registerPushTokenCallCount == 2)
        #expect(store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(!store.pushCoordinator.isPermissionDenied)
    }

    @Test("Permission withdrawal arriving while registration POST is in flight clears after POST completes")
    @MainActor
    func withdrawalDuringInFlightRegisterClearsCleanly() async throws {
        let harness = try PushShellHarness(
            initialAuthorizationStatus: .authorized,
            pushEnvironment: .production
        )
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: PushShellHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)

        let registerGate = FakeSuspensionGate()
        prodSession.fakes.push.setRegisterHandler { request in
            try await registerGate.wait()
            return DevicePushRegistrationStatus(
                deviceID: "dev_prod",
                isRegistered: true,
                environment: request.environment
            )
        }

        let registerTask = Task {
            await store.pushCoordinator.handleDeviceToken(Data([0x11, 0x22, 0x33, 0x44]))
        }
        await registerGate.waitUntilArrivals()

        harness.notificationCenter.setStatus(.denied)
        let withdrawalTask = Task { await store.handleSceneDidBecomeActive() }

        registerGate.open()
        await registerTask.value
        await withdrawalTask.value

        #expect(prodSession.fakes.push.registerPushTokenCallCount == 1)
        #expect(prodSession.fakes.push.clearPushTokenCallCount == 1)
        #expect(!store.pushCoordinator.isRegisteredOnActiveServer)
        #expect(store.pushCoordinator.isPermissionDenied)
    }

    @Test("Active server registration does not clear forced re-registration for another server after ambiguous DELETE")
    @MainActor
    func forcedReregistrationIsTrackedPerServerAfterAmbiguousDelete() async throws {
        let harness = try PushShellHarness(
            initialAuthorizationStatus: .authorized,
            pushEnvironment: .production
        )
        defer { harness.cleanup() }

        let (prodID, stagingID) = try Self.enrollProdAndStaging(in: harness)
        let store = harness.makeShellStore()
        let tokenData = Data([0xFA, 0xCE, 0x00, 0x01])

        // Register token on prod, then switch to staging and register there too.
        await store.pushCoordinator.handleDeviceToken(tokenData)
        await store.switchServer(to: stagingID)
        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.fakes.push.registerPushTokenCallCount == 1)

        // Make prod's transient DELETE fail ambiguously while staging's DELETE succeeds.
        harness.sessionFactory.setSessionConfigurator { profile, fakes in
            if profile.id == prodID {
                fakes.push.enqueueClearResponse(.failure(.transport(message: "connection reset")))
            }
        }
        harness.notificationCenter.setStatus(.denied)
        await store.handleSceneDidBecomeActive()
        #expect(stagingSession.fakes.push.clearPushTokenCallCount == 1)

        // Restore permission: staging re-registers cleanly.
        harness.sessionFactory.setSessionConfigurator(nil)
        harness.notificationCenter.setStatus(.authorized)
        await store.handleSceneDidBecomeActive()
        #expect(stagingSession.fakes.push.registerPushTokenCallCount == 2)

        // Switching back to prod must bypass its stale local record and POST to prod.
        await store.switchServer(to: prodID)
        let latestProdSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(latestProdSession.profileID == prodID)
        #expect(latestProdSession.fakes.push.registerPushTokenCallCount == 1)
        #expect(store.pushCoordinator.isRegisteredOnActiveServer)
    }

    @Test("Real server push without server_id switches to inactive server owning the rule")
    @MainActor
    func realServerPayloadSwitchesToInactiveServerOwningRule() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        let (prodID, stagingID) = try Self.enrollProdAndStaging(in: harness)
        let prodSnapshot = Self.makeSingleAlertSnapshot(ruleID: "prod-only/cpu.high", status: .ok)
        let stagingSnapshot = Self.makeSingleAlertSnapshot(
            ruleID: "staging-only/db.connections",
            groupKey: "region=us-east-1",
            status: .firing
        )
        harness.sessionFactory.setSessionConfigurator { profile, fakes in
            fakes.alerts.setResponse(.success(profile.id == stagingID ? stagingSnapshot : prodSnapshot))
        }

        let store = harness.makeShellStore()
        #expect(store.activeServer?.id == prodID)

        // Exact server APNs payload: NO server_id and NO server_url.
        let handled = await store.handleNotificationPayload(
            PushShellHarness.makeFiringPayload(ruleID: "staging-only/db.connections")
        )
        #expect(handled)
        #expect(store.activeServer?.id == stagingID)
        #expect(store.router.selectedTab == .dashboards)
        #expect(
            store.router.dashboardsPath == [
                .alertDetail(
                    ruleID: "staging-only/db.connections",
                    timeRange: .absolute(from: PushShellHarness.windowFrom, to: PushShellHarness.windowTo)
                )
            ]
        )
    }

    @Test("Real server push with shared rule_id disambiguates inactive server by fired_at and group_key")
    @MainActor
    func realServerPayloadDisambiguatesSharedRuleByTimestamp() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        let (prodID, stagingID) = try Self.enrollProdAndStaging(in: harness)
        let sharedRuleID = "game-server/api.latency.p99"
        let firedAt = Date(timeIntervalSince1970: 1_788_027_000)

        let prodSnapshot = Self.makeSingleAlertSnapshot(
            ruleID: sharedRuleID,
            groupKey: "region=eu-west-1",
            status: .ok,
            since: firedAt.addingTimeInterval(-7_200)
        )
        let stagingSnapshot = Self.makeSingleAlertSnapshot(
            ruleID: sharedRuleID,
            groupKey: "region=us-east-1",
            status: .firing,
            since: firedAt,
            lastNotifiedAt: firedAt
        )
        harness.sessionFactory.setSessionConfigurator { profile, fakes in
            fakes.alerts.setResponse(.success(profile.id == stagingID ? stagingSnapshot : prodSnapshot))
        }

        harness.pushBridge.didReceiveLaunchNotification(
            PushShellHarness.makeFiringPayload(ruleID: sharedRuleID)
        )
        let store = harness.makeShellStore()
        #expect(store.activeServer?.id == prodID)
        #expect(store.router.selectedTab == .dashboards)
        #expect(store.router.dashboardsPath.count == 1)

        await store.handleSceneDidBecomeActive()
        #expect(store.activeServer?.id == stagingID)
        #expect(
            store.router.dashboardsPath == [
                .alertDetail(
                    ruleID: sharedRuleID,
                    timeRange: .absolute(from: PushShellHarness.windowFrom, to: PushShellHarness.windowTo)
                )
            ]
        )
    }

    @MainActor
    private static func enrollProdAndStaging(in harness: PushShellHarness) throws -> (String, String) {
        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: PushShellHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
        let stagingID = try harness.enrollServer(
            displayName: "staging",
            url: PushShellHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )
        return (prodID, stagingID)
    }

    private static func makeSingleAlertSnapshot(
        ruleID: String,
        groupKey: String? = nil,
        status: AlertStatus,
        since: Date = PushShellHarness.windowFrom,
        lastNotifiedAt: Date? = nil
    ) -> AlertsSnapshot {
        AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: ruleID,
                    groupKey: groupKey,
                    status: status,
                    severity: .critical,
                    since: since,
                    lastEvaluatedAt: PushShellHarness.windowTo,
                    lastNotifiedAt: lastNotifiedAt
                )
            ],
            history: []
        )
    }
}
