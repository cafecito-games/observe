// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Issue #511 — Native macOS Multi-Window, Routing & Subtitle Formatting")
@MainActor
struct ObserveMacAppChromeAndCoordinationTests {
    // MARK: - Window Route & Subtitle Formatting (§4.1.1, §4.1.3)

    @Test("ObserveWindowRoute Codable round-trip preserves serverID and destinations")
    func windowRouteCodableRoundTrip() throws {
        let publishedID = DashboardCatalogID(source: .published, stableID: "checkout-health")
        let dashboardRoute = ObserveWindowRoute(
            serverID: "srv-prod",
            destination: .dashboard(publishedID)
        )
        let encoded = try JSONEncoder().encode(dashboardRoute)
        let decoded = try JSONDecoder().decode(ObserveWindowRoute.self, from: encoded)
        #expect(decoded == dashboardRoute)
        #expect(decoded.destination.sidebarSelection == .dashboard(publishedID))

        let exploreRoute = ObserveWindowRoute(
            serverID: "srv-staging",
            destination: .explore(.logs)
        )
        let encodedExplore = try JSONEncoder().encode(exploreRoute)
        let decodedExplore = try JSONDecoder().decode(ObserveWindowRoute.self, from: encodedExplore)
        #expect(decodedExplore == exploreRoute)
        #expect(decodedExplore.destination.sidebarSelection == .explore(.logs))
    }

    @Test("ObserveRangeSubtitleFormatter matches §4.1.3 relative and absolute strings")
    func rangeSubtitleFormatterMatchesSpec() {
        #expect(ObserveRangeSubtitleFormatter.subtitle(for: .last15Minutes) == "Last 15 minutes")
        #expect(ObserveRangeSubtitleFormatter.subtitle(for: .last1Hour) == "Last hour")
        #expect(ObserveRangeSubtitleFormatter.subtitle(for: .last6Hours) == "Last 6 hours")
        #expect(ObserveRangeSubtitleFormatter.subtitle(for: .last24Hours) == "Last 24 hours")
        #expect(ObserveRangeSubtitleFormatter.subtitle(for: .last7Days) == "Last 7 days")
        #expect(ObserveRangeSubtitleFormatter.subtitle(forDocumentRange: "1h") == "Last hour")
        #expect(ObserveRangeSubtitleFormatter.subtitle(forDocumentRange: "15m") == "Last 15 minutes")

        var calendar = Calendar(identifier: .gregorian)
        let utc = TimeZone(secondsFromGMT: 0)!
        calendar.timeZone = utc
        let start = calendar.date(
            from: DateComponents(year: 2026, month: 12, day: 24, hour: 9, minute: 0)
        )!
        let end = calendar.date(
            from: DateComponents(year: 2026, month: 12, day: 24, hour: 10, minute: 30)
        )!
        let formatted = ObserveRangeSubtitleFormatter.subtitle(
            for: .absolute(from: start, to: end),
            timeZone: utc
        )
        #expect(formatted == "Dec 24, 09:00 – 10:30")
    }

    // MARK: - Multi-Window Isolation, Edit Lock & Single-Window Push Routing (§4.1.4)

    @Test("Two macOS windows isolate active server, board selection, and time range")
    func multiWindowStateIsolation() async throws {
        let fixture = try makeMultiWindowFixture()
        defer { fixture.cleanup() }

        let paymentsID = DashboardCatalogID(source: .published, stableID: "payments")
        let windowAID = UUID()
        let windowBID = UUID()
        let windowA = try fixture.coordinator.makeWindowShellStore(
            windowID: windowAID,
            route: ObserveWindowRoute(serverID: "srv-prod", destination: .dashboard(.builtInOnCall))
        )
        let windowB = try fixture.coordinator.makeWindowShellStore(
            windowID: windowBID,
            route: ObserveWindowRoute(serverID: "srv-staging", destination: .dashboard(paymentsID))
        )

        #expect(windowA.activeServer?.id == "srv-prod")
        #expect(windowB.activeServer?.id == "srv-staging")
        #expect(windowA.router.selectedDashboardID == .builtInOnCall)
        #expect(windowB.router.selectedDashboardID == paymentsID)

        // Mutate window A; window B must stay completely isolated.
        windowA.setSelectedTimeRange(.last15Minutes)
        windowB.setSelectedTimeRange(.last24Hours)
        windowA.router.applySidebarSelection(.explore(.issues))

        #expect(windowA.selectedTimeRange == .last15Minutes)
        #expect(windowB.selectedTimeRange == .last24Hours)
        #expect(windowA.router.selectedTab == .issues)
        #expect(windowB.router.selectedTab == .dashboards)
        #expect(windowB.router.selectedDashboardID == paymentsID)

        // Adding a third server notifies all windows without switching window B away from staging.
        try fixture.enrollServer(
            id: "srv-dev",
            name: "dev",
            urlString: "https://dev.observe.example.com",
            activate: false
        )
        fixture.coordinator.notifyProfilesDidChange(sourceWindowID: windowAID)
        await fixture.coordinator.lastProfileSyncTask?.value

        #expect(windowB.enrolledProfiles.count == 3)
        #expect(windowB.activeServer?.id == "srv-staging")

        fixture.coordinator.unregisterWindow(id: windowAID)
        fixture.coordinator.unregisterWindow(id: windowBID)
    }

    @Test("Single-window edit lock and single-window push routing coordinate cleanly across windows")
    func editLockAndSingleWindowPushRouting() async throws {
        let fixture = try makeMultiWindowFixture()
        defer { fixture.cleanup() }

        let paymentsID = DashboardCatalogID(source: .published, stableID: "payments")
        let windowAID = UUID()
        let windowBID = UUID()
        let windowA = try fixture.coordinator.makeWindowShellStore(
            windowID: windowAID,
            route: ObserveWindowRoute(serverID: "srv-prod", destination: .dashboard(.builtInOnCall))
        )
        let windowB = try fixture.coordinator.makeWindowShellStore(
            windowID: windowBID,
            route: ObserveWindowRoute(serverID: "srv-staging", destination: .dashboard(paymentsID))
        )
        windowA.router.applySidebarSelection(.explore(.issues))

        // Single-window edit lock prevents editing the same (server, board) in both windows.
        let lockA = fixture.coordinator.tryAcquireEditLock(
            serverID: "srv-prod",
            boardID: .builtInOnCall,
            boardTitle: "On call",
            windowID: windowAID
        )
        #expect(lockA == nil)

        let conflictB = fixture.coordinator.tryAcquireEditLock(
            serverID: "srv-prod",
            boardID: .builtInOnCall,
            boardTitle: "On call",
            windowID: windowBID
        )
        #expect(conflictB == ObserveEditLockConflict(boardTitle: "On call", ownerWindowID: windowAID))

        fixture.coordinator.releaseEditLocks(forWindowID: windowAID)
        let lockBAfterRelease = fixture.coordinator.tryAcquireEditLock(
            serverID: "srv-prod",
            boardID: .builtInOnCall,
            boardTitle: "On call",
            windowID: windowBID
        )
        #expect(lockBAfterRelease == nil)

        // Single-window push routing delivers exclusively to the most recently key window (windowB).
        fixture.coordinator.noteWindowBecameKey(id: windowBID)
        let alertNotification = AlertPushNotification(
            ruleID: "checkout/high-p99",
            serverID: "srv-staging"
        )
        fixture.pushBridge.didReceiveAlertNotification(alertNotification)
        await fixture.coordinator.lastPushRoutingTask?.value

        #expect(windowB.router.dashboardsPath.count == 1)
        #expect(windowA.router.dashboardsPath.isEmpty)
        #expect(windowA.router.selectedTab == .issues)

        fixture.coordinator.unregisterWindow(id: windowAID)
        fixture.coordinator.unregisterWindow(id: windowBID)
    }

    // MARK: - Programmatic List(selection:) Path Preservation (§4.2.1)

    @Test("Programmatic route push suppresses implicit empty-path reset from sidebar List(selection:)")
    func programmaticSelectionPreservesDetailPath() async {
        let router = AppRouter(selectedTab: .issues)
        router.openAlertDetail(ruleID: "edge/latency-p99", timeRange: .last1Hour, replacingStack: true)

        #expect(router.selectedTab == .dashboards)
        #expect(router.regularDetailPath.count == 1)

        // Simulate SwiftUI NavigationSplitView trying to wipe regularDetailPath on selection change.
        router.applyRegularDetailPath([])
        #expect(router.regularDetailPath.count == 1)

        // After the layout turn completes, a genuine user Back action pops cleanly.
        await Task.yield()
        router.applyRegularDetailPath([])
        #expect(router.regularDetailPath.isEmpty)
    }

    // MARK: - Helpers

    private func makeMultiWindowFixture() throws -> MultiWindowTestFixture {
        let container = try ObserveModelContainerFactory.makeContainer(inMemory: true)
        let credentials = InMemoryCredentialStore()
        let profileStore = ServerProfileStore(modelContainer: container, credentialStore: credentials)
        let sessionFactory = RecordingServiceSessionFactory()
        let pushBridge = ObservePushBridge()
        let suiteName = "games.cafecito.observe.test.multiwindow.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let coordinator = ObserveMacAppCoordinator(
            modelContainer: container,
            credentialStore: credentials,
            serviceSessionFactory: sessionFactory,
            pushBridge: pushBridge,
            userDefaults: defaults
        )
        let fixture = MultiWindowTestFixture(
            profileStore: profileStore,
            pushBridge: pushBridge,
            coordinator: coordinator,
            defaults: defaults,
            suiteName: suiteName
        )
        try fixture.enrollServer(
            id: "srv-prod",
            name: "prod",
            urlString: "https://prod.observe.example.com",
            activate: true
        )
        try fixture.enrollServer(
            id: "srv-staging",
            name: "staging",
            urlString: "https://staging.observe.example.com",
            activate: false
        )
        return fixture
    }
}

@MainActor
private struct MultiWindowTestFixture {
    let profileStore: ServerProfileStore
    let pushBridge: ObservePushBridge
    let coordinator: ObserveMacAppCoordinator
    let defaults: UserDefaults
    let suiteName: String

    func enrollServer(id: String, name: String, urlString: String, activate: Bool) throws {
        try profileStore.saveEnrolledServer(
            EnrolledServerRegistration(
                profileID: id,
                displayName: name,
                serverURL: URL(string: urlString)!,
                deviceID: "dev-\(name)",
                deviceDisplayName: "Mac Studio",
                token: "obs_dev_\(name)_token_1234567890",
                pinnedFingerprint: nil,
                grants: [.query, .alertPush],
                createdAt: Date(timeIntervalSince1970: 1_700_000_000),
                activate: activate
            )
        )
    }

    func cleanup() {
        defaults.removePersistentDomain(forName: suiteName)
    }
}
