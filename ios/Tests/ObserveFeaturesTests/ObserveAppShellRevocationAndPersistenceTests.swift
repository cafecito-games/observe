// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import SwiftUI
import Testing

@Suite("App Shell Store — Revocation, Persistence & Views")
struct ObserveShellRevocationPersistenceTests {
    @Test("Revoked token clears server, invalidates caches, resets stacks, and routes to enrolment with explanation")
    @MainActor
    func revokedTokenRoutesToEnrollmentWithExplanation() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let serverUUID = UUID()
        _ = try harness.enrollServer(
            profileID: serverUUID.uuidString,
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        harness.populateAllStacks(on: store.router)

        await store.handleRevokedToken(
            for: serverUUID,
            reason: "Revoked from CLI via 'observe devices revoke dev_prod_1'."
        )

        guard case .enrollment(let notice) = store.rootRoute else {
            Issue.record("Expected enrolment route after token revocation")
            return
        }
        let guidance = try #require(notice).guidance
        #expect(guidance.requiresReenrollment)
        #expect(!guidance.isRetryable)
        #expect(guidance.title.localizedCaseInsensitiveContains("revoked"))
        #expect(guidance.message.localizedCaseInsensitiveContains("prod"))
        #expect(guidance.detail == "Revoked from CLI via 'observe devices revoke dev_prod_1'.")

        #expect(store.enrolledProfiles.isEmpty)
        #expect(!store.canCancelRootEnrollment)
        #expect(store.activeServer == nil)
        #expect(store.activeServices == nil)
        #expect(!store.router.hasAnyPushedRoutes)
        #expect(try harness.profileStore.fetchSnapshots().isEmpty)
        #expect(try harness.credentialStore.loadCredentials(forProfileID: serverUUID.uuidString) == nil)
        #expect(prodSession.allReadServiceInvalidationCounts() == Array(repeating: 1, count: 7))
        #expect(prodSession.teardownCount == 1)
    }

    @Test("Revoking active server when a second server remains allows returning to the remaining server")
    @MainActor
    func revokingActiveServerWithBackupAllowsCancelToRemainingServer() async throws {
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
        await store.handleRevokedToken(for: prodID, reason: "Token expired")

        guard case .enrollment(.tokenRevoked) = store.rootRoute else {
            Issue.record("Expected tokenRevoked enrolment route")
            return
        }
        #expect(store.canCancelRootEnrollment)
        #expect(store.enrolledProfiles.map(\.id) == [stagingID])

        await store.cancelRootEnrollmentIfPossible()
        #expect(store.rootRoute == .mainShell(activeServerID: stagingID))
        #expect(store.activeServer?.id == stagingID)
    }

    @Test("Fingerprint mismatch re-enrolment wipes stale pin and routes to enrolment with mismatch banner")
    @MainActor
    func fingerprintMismatchReenrollmentRoutesWithExplanation() async throws {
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
        store.router.openIssueDetail(groupID: "grp-7", timeRange: .last1Hour)

        await store.handleReenrollmentRequired(
            for: prodID,
            error: .fingerprintMismatch(
                expected: EnrollmentTestFixtures.prodFingerprintHex,
                actual: EnrollmentTestFixtures.stagingFingerprintHex
            )
        )

        guard case .enrollment(.certificateFingerprintMismatch) = store.rootRoute else {
            Issue.record("Expected certificateFingerprintMismatch enrolment route")
            return
        }
        #expect(store.enrollmentNotice?.guidance.requiresReenrollment == true)
        #expect(!store.router.hasAnyPushedRoutes)
        #expect(prodSession.fakes.alerts.invalidateCacheCallCount == 1)
    }

    @Test("Persists and restores last-used tab and TimeRange across relaunches in isolated UserDefaults")
    @MainActor
    func persistsAndRestoresLastTabAndTimeRange() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let firstLaunch = harness.makeShellStore()
        #expect(firstLaunch.router.selectedTab == .dashboards)
        #expect(firstLaunch.router.selectedDashboardID == .builtInOnCall)
        #expect(firstLaunch.selectedTimeRange == .last1Hour)

        firstLaunch.router.selectedTab = .metrics
        firstLaunch.setSelectedTimeRange(.last24Hours)

        #expect(
            harness.userDefaults.string(forKey: ObserveShellPreferencesKeys.lastSelectedTab) == "metrics"
        )
        #expect(harness.userDefaults.data(forKey: ObserveShellPreferencesKeys.lastTimeRange) != nil)

        let secondLaunch = harness.makeShellStore()
        #expect(secondLaunch.router.selectedTab == .metrics)
        #expect(secondLaunch.selectedTimeRange == .last24Hours)

        let customRange = TimeRange.absolute(
            from: Date(timeIntervalSince1970: 1_765_200_000),
            to: Date(timeIntervalSince1970: 1_765_203_600)
        )
        secondLaunch.router.selectedTab = .traces
        secondLaunch.setSelectedTimeRange(customRange)

        let thirdLaunch = harness.makeShellStore()
        #expect(thirdLaunch.router.selectedTab == .traces)
        #expect(thirdLaunch.selectedTimeRange == customRange)

        harness.userDefaults.set("not-a-tab", forKey: ObserveShellPreferencesKeys.lastSelectedTab)
        harness.userDefaults.set(Data([0xFF, 0x00]), forKey: ObserveShellPreferencesKeys.lastTimeRange)
        let corruptedLaunch = harness.makeShellStore()
        #expect(corruptedLaunch.router.selectedTab == .dashboards)
        #expect(corruptedLaunch.selectedTimeRange == .last1Hour)

        // Legacy persisted "now" value migrates idempotently to ".dashboards".
        harness.userDefaults.set("now", forKey: ObserveShellPreferencesKeys.lastSelectedTab)
        let migratedLaunch = harness.makeShellStore()
        #expect(migratedLaunch.router.selectedTab == .dashboards)
        #expect(
            harness.userDefaults.string(forKey: ObserveShellPreferencesKeys.lastSelectedTab) == "dashboards"
        )
        let replayedLaunch = harness.makeShellStore()
        #expect(replayedLaunch.router.selectedTab == .dashboards)
    }

    @Test("Constructs main shell, server switcher, and all tab and route destination views on MainActor")
    @MainActor
    func constructsShellAndDestinationViews() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let context = try #require(store.makeShellContext())
        let registry = ObserveShellScreenRegistry.default

        let rootView = ObserveRootView(shellStore: store, screenRegistry: registry)
        let shellView = ObserveMainShellView(shellStore: store, screenRegistry: registry)
        let switcherView = ObserveServerSwitcherView(shellStore: store)

        #expect(String(describing: type(of: rootView)) == "ObserveRootView")
        #expect(String(describing: type(of: shellView)) == "ObserveMainShellView")
        #expect(String(describing: type(of: switcherView)) == "ObserveServerSwitcherView")

        _ = registry.makeDashboardsCatalogRoot(context)
        _ = registry.makeDashboardViewer(.builtInOnCall, context)
        _ = registry.makeAlertDetail("api.latency.p99", .last1Hour, context)
        _ = registry.makeIssuesRoot(context)
        _ = registry.makeIssueDetail("grp-1", .last6Hours, context)
        _ = registry.makeLogsRoot(context)
        _ = registry.makeScopedLogs(LogScope(timeRange: .last1Hour, service: "checkout-api"), context)
        _ = registry.makeMetricsRoot(context)
        _ = registry.makeMetricsQuery(MetricScope(metricName: "api.latency", timeRange: .last24Hours), context)
        _ = registry.makeTracesRoot(context)
        _ = registry.makeTraceDetail("trace-123", .last15Minutes, context)
    }
}
