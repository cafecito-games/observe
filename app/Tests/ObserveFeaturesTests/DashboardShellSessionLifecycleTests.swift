// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Shell — Composite Identity & Session Lifecycle")
struct DashboardShellSessionLifecycleTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_788_027_000)

    @Test("Same-named built-in, local, and published dashboards retain distinct composite IDs and isolated stores")
    @MainActor
    func compositeCatalogIDsPreventSameNameCollisions() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try Self.enrollProd(in: harness)
        try Self.seedSameNamedLocalAndPublishedOnCall(in: harness, serverProfileID: prodID)

        let shellStore = harness.makeShellStore()
        let session = try #require(shellStore.dashboardSession)
        await session.loadCatalogIfNeeded()

        let entries = session.catalogStore.entries
        #expect(entries.count == 3)
        #expect(entries.map(\.dashboardName) == ["on-call", "on-call", "on-call"])
        #expect(entries.map(\.source) == [.builtIn, .local, .published])
        #expect(entries.map(\.badgeText) == ["BUILT-IN", "LOCAL", "PUB"])
        #expect(Set(entries.map(\.id)).count == 3)

        let localID = DashboardCatalogID(source: .local, stableID: "local-on-call-uuid")
        let publishedID = DashboardCatalogID(source: .published, stableID: "on-call")

        let builtInStore = session.boardStore(for: .builtInOnCall)
        let localStore = session.boardStore(for: localID)
        let publishedStore = session.boardStore(for: publishedID)
        #expect(builtInStore !== localStore)
        #expect(localStore !== publishedStore)

        localStore.setRangeOverride(.last24Hours)
        #expect(builtInStore.viewerState.rangeOverride == nil)
        #expect(publishedStore.viewerState.rangeOverride == nil)

        shellStore.router.applySidebarSelection(.dashboard(localID))
        #expect(shellStore.router.sidebarSelection == .dashboard(localID))
        shellStore.router.applySidebarSelection(.dashboard(publishedID))
        #expect(shellStore.router.sidebarSelection == .dashboard(publishedID))
    }

    @Test("Server switch disposes outgoing dashboard session, cancels active stores, and resets selection")
    @MainActor
    func serverSwitchDisposesDashboardSessionAndResetsSelection() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try Self.enrollProd(in: harness)
        let stagingID = try Self.enrollStaging(in: harness)

        let shellStore = harness.makeShellStore()
        let prodSession = try #require(shellStore.dashboardSession)
        #expect(prodSession.serverProfileID == prodID)

        await prodSession.loadCatalogIfNeeded()
        shellStore.router.openDashboard(DashboardCatalogID(source: .published, stableID: "checkout-health"))
        shellStore.router.openAlertDetail(ruleID: "prod/latency", timeRange: .last1Hour)

        let prodBoardStore = prodSession.boardStore(for: .builtInOnCall)
        prodBoardStore.onAppear()
        #expect(prodBoardStore.isVisible)
        #expect(prodSession.cachedBoardCount == 1)

        await shellStore.switchServer(to: stagingID)
        #expect(prodSession.isDisposed)
        #expect(prodSession.cachedBoardCount == 0)
        #expect(!prodBoardStore.isVisible)
        #expect(!prodBoardStore.isPollingActive)

        let stagingSession = try #require(shellStore.dashboardSession)
        #expect(stagingSession !== prodSession)
        #expect(stagingSession.serverProfileID == stagingID)
        #expect(!stagingSession.isDisposed)
        #expect(shellStore.router.selectedDashboardID == .builtInOnCall)
        #expect(shellStore.router.dashboardsPath.isEmpty)
    }

    @Test("Token revocation disposes dashboard session and recovery creates a fresh session")
    @MainActor
    func tokenRevocationDisposesSessionAndRecoveryCreatesFreshSession() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        let prodID = try Self.enrollProd(in: harness)
        let stagingID = try Self.enrollStaging(in: harness)

        let shellStore = harness.makeShellStore()
        await shellStore.switchServer(to: stagingID)

        let stagingSession = try #require(shellStore.dashboardSession)
        await stagingSession.loadCatalogIfNeeded()
        let stagingBoardStore = stagingSession.boardStore(for: .builtInOnCall)
        stagingBoardStore.onAppear()
        shellStore.router.openDashboard(DashboardCatalogID(source: .published, stableID: "checkout-health"))

        await shellStore.handleRevokedToken(for: stagingID, reason: "Token revoked")
        #expect(stagingSession.isDisposed)
        #expect(!stagingBoardStore.isVisible)
        #expect(!stagingBoardStore.isPollingActive)
        #expect(shellStore.dashboardSession == nil)
        #expect(shellStore.router.selectedDashboardID == .builtInOnCall)
        #expect(shellStore.router.dashboardsPath.isEmpty)

        await shellStore.cancelRootEnrollmentIfPossible()
        let restoredSession = try #require(shellStore.dashboardSession)
        #expect(restoredSession.serverProfileID == prodID)
        #expect(!restoredSession.isDisposed)
        #expect(restoredSession !== stagingSession)
    }

    @Test("Dashboard session fails closed when local dashboard persistence cannot be opened")
    @MainActor
    func dashboardSessionFailsClosedOnLocalStorageError() throws {
        struct LocalStoreFailure: Error, LocalizedError {
            var errorDescription: String? { "Local dashboard store locked." }
        }

        let harness = try ShellTestHarness()
        defer { harness.cleanup() }
        _ = try Self.enrollProd(in: harness)

        #if os(iOS)
            let shellStore = ObserveAppShellStore(
                profileStore: harness.profileStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: {
                    throw LocalStoreFailure()
                },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                cameraAuthorizationProvider: EnrollmentStubCameraProvider(initialStatus: .denied),
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: harness.userDefaults
            )
        #else
            let shellStore = ObserveAppShellStore(
                profileStore: harness.profileStore,
                serviceSessionFactory: harness.sessionFactory,
                localDashboardRepositoryProvider: {
                    throw LocalStoreFailure()
                },
                enrollmentClientFactory: FakeEnrollmentClientFactory(service: FakeEnrollmentService.empty()),
                pushNotificationCenter: FakePushNotificationCenter(initialStatus: .notDetermined),
                remoteNotificationRegistrar: FakeRemoteNotificationRegistrar(),
                userDefaults: harness.userDefaults
            )
        #endif

        let session = try #require(shellStore.dashboardSession)
        #expect(session.catalogStore.catalogState.isFailed)
        #expect(session.catalogStore.localStorageError != nil)
        #expect(session.catalogStore.entries.isEmpty)
    }

    @Test("Failed or loading catalog alert refresh overrides stale cached board snapshot with unknown indicator")
    @MainActor
    func failedCatalogRefreshOverridesStaleCachedBoardSnapshot() async throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }
        _ = try Self.enrollProd(in: harness)

        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.alerts.setResponse(.success(AlertsSnapshot(states: [], history: [])))
        }

        let shellStore = harness.makeShellStore()
        let session = try #require(shellStore.dashboardSession)
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)

        await session.loadCatalogIfNeeded()
        let onCallEntry = try #require(session.catalogStore.builtInOnCallEntry)
        let boardStore = session.boardStore(for: .builtInOnCall)
        await boardStore.refresh()
        #expect(session.alertIndicator(for: onCallEntry) == .healthy)

        // Simulate alerts failing on subsequent catalog refresh while old board store remains cached.
        prodSession.fakes.alerts.setResponse(.failure(.unreachable(message: "alerts offline")))
        await session.refreshCatalog()
        #expect(session.alertIndicator(for: onCallEntry) == .unknown)

        // When alerts recover with a firing rule, cached inactive board reflects the fresh firing state.
        let firing = AlertState(
            ruleID: "payments/error-spike",
            status: .firing,
            severity: .critical,
            since: Self.referenceDate.addingTimeInterval(-60),
            lastEvaluatedAt: Self.referenceDate
        )
        prodSession.fakes.alerts.setResponse(.success(AlertsSnapshot(states: [firing], history: [])))
        await session.refreshCatalog()
        #expect(session.alertIndicator(for: onCallEntry) == .firing(count: 1))
    }

    @MainActor
    private static func enrollProd(in harness: ShellTestHarness) throws -> String {
        try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex,
            activate: true
        )
    }

    @MainActor
    private static func enrollStaging(in harness: ShellTestHarness) throws -> String {
        try harness.enrollServer(
            displayName: "staging",
            url: ShellTestHarness.stagingURL,
            token: "obs_dev_stag_token_2222222222",
            fingerprintHex: EnrollmentTestFixtures.stagingFingerprintHex,
            activate: false
        )
    }

    @MainActor
    private static func seedSameNamedLocalAndPublishedOnCall(
        in harness: ShellTestHarness,
        serverProfileID: String
    ) throws {
        let localJSON = Self.makeBoardJSON(
            dashboard: "on-call",
            title: "On call (local copy)",
            widgetsJSON: """
                { "type": "note", "title": "Local runbook", "markdown": "Local notes" }
                """
        )
        try harness.localDashboardRepository.upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: "local-on-call-uuid",
            rawJSON: localJSON,
            isBuiltInOverride: false,
            now: referenceDate
        )

        let publishedDoc = try DashboardDecoder.decodeDocument(
            from: Self.makeBoardJSON(
                dashboard: "on-call",
                title: "On call (team published)",
                widgetsJSON: """
                    { "type": "alert_status", "title": "Team alerts", "ruleset": "team" }
                    """
            )
        )
        let summary = DashboardSummary(
            name: "on-call",
            title: "On call (team published)",
            revision: 3,
            updatedAt: referenceDate,
            updatedBy: "cli",
            widgetCount: 1
        )
        let record = DashboardRecord(
            name: "on-call",
            revision: 3,
            createdAt: referenceDate,
            updatedAt: referenceDate,
            updatedBy: "cli",
            document: publishedDoc,
            rawJSON: publishedDoc.rawJSON
        )
        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.dashboards.setListResponse(.success([summary]))
            fakes.dashboards.setRecordResponse(.success(record))
            fakes.alerts.setResponse(.success(AlertsSnapshot(states: [], history: [])))
        }
    }

    private static func makeBoardJSON(dashboard: String, title: String, widgetsJSON: String) -> Data {
        let json = """
            {
              "version": 1,
              "dashboard": "\(dashboard)",
              "title": "\(title)",
              "range": "1h",
              "refresh": "30s",
              "sections": [
                {
                  "id": "main",
                  "title": "Main",
                  "rows": [{ "height": "compact", "widgets": [\(widgetsJSON)] }]
                }
              ]
            }
            """
        return Data(json.utf8)
    }
}
