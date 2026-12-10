// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Security
import Testing
import UserNotifications

@Suite("Push Notifications — Deep Linking, Live Refresh & Pre-First-Unlock Keychain")
struct PushDeepLinkAndKeychainTests {
    private static let prodURL = URL(string: "https://prod.observe.example.com:8081")!
    private static let stagingURL = URL(string: "https://staging.observe.example.com:8443")!

    private static let windowFrom = Date(timeIntervalSince1970: 1_788_026_400)
    private static let windowTo = Date(timeIntervalSince1970: 1_788_027_300)

    private static func makeFiringPayload(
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

    @Test("Foreground presentation options visibly present banner, list, and sound")
    @MainActor
    func foregroundPresentationOptionsAreVisible() {
        let bridge = ObservePushBridge()
        let staticOptions = ObservePushBridge.defaultForegroundPresentationOptions
        let instanceOptions = bridge.foregroundPresentationOptions(for: Self.makeFiringPayload())

        for options in [staticOptions, instanceOptions] {
            #expect(options.contains(.banner))
            #expect(options.contains(.list))
            #expect(options.contains(.sound))
        }
    }

    @Test("Cold launch deep link lands directly on Alert Detail synchronously without flashing Dashboards")
    @MainActor
    func coldLaunchDeepLinkLandsDirectlyOnAlertDetailWithoutFlash() throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        // Persist a different last-used tab to prove cold-launch notification overrides it synchronously.
        let preferences = ObserveShellPreferencesStore(userDefaults: harness.userDefaults)
        preferences.saveLastSelectedTab(.issues)

        // Simulate UIApplicationDelegate buffering launch notification before ObserveAppShellStore initializes.
        let parsed = harness.pushBridge.didReceiveLaunchNotification(Self.makeFiringPayload())
        #expect(parsed?.ruleID == "game-server/api.latency.p99")
        #expect(harness.pushBridge.pendingLaunchNotification != nil)

        let store = harness.makeShellStore()

        // Synchronously resolved before first render pass: zero flash of Dashboards or Issues.
        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.router.selectedTab == .dashboards)
        #expect(
            store.router.dashboardsPath == [
                .alertDetail(
                    ruleID: "game-server/api.latency.p99",
                    timeRange: .absolute(from: Self.windowFrom, to: Self.windowTo)
                )
            ]
        )
        #expect(harness.pushBridge.pendingLaunchNotification == nil)
        #expect(store.consumePendingAlertForceRefresh(for: "game-server/api.latency.p99"))
        #expect(!store.consumePendingAlertForceRefresh(for: "game-server/api.latency.p99"))
    }

    @Test("Background and foreground taps open Alert Detail, switch matching server, and bump refresh token")
    @MainActor
    func backgroundAndForegroundTapDeepLinksAndSwitchesServer() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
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
        #expect(store.activeServer?.id == prodID)
        store.router.selectedTab = .logs
        store.router.openScopedLogs(LogScope(timeRange: .last1Hour, service: "checkout"))

        // Tap notification targeting staging while app is open on Logs tab.
        let stagingPayload = Self.makeFiringPayload(
            ruleID: "staging-app/db.connections",
            serverURL: Self.stagingURL
        )
        let handled = await store.handleNotificationPayload(stagingPayload)
        #expect(handled)
        #expect(store.activeServer?.id == stagingID)
        #expect(store.router.selectedTab == .dashboards)
        #expect(
            store.router.dashboardsPath == [
                .alertDetail(
                    ruleID: "staging-app/db.connections",
                    timeRange: .absolute(from: Self.windowFrom, to: Self.windowTo)
                )
            ]
        )

        let stagingSession = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(stagingSession.fakes.alerts.invalidateCacheCallCount == 1)

        // Tapping another notification for the same alert bumps pushAlertRefreshToken for in-place refresh.
        let previousRefreshToken = store.pushAlertRefreshToken
        let handledAgain = await store.handleNotificationPayload(stagingPayload)
        #expect(handledAgain)
        #expect(store.pushAlertRefreshToken != previousRefreshToken)
        #expect(store.pushAlertRefreshRuleID == "staging-app/db.connections")
        #expect(stagingSession.fakes.alerts.invalidateCacheCallCount == 2)
    }

    @Test("Stale firing notification refreshes live AlertService state and shows recovered ok status")
    @MainActor
    func staleNotificationRefreshesLiveStateInsteadOfRenderingPayload() async throws {
        let harness = try PushShellHarness(initialAuthorizationStatus: .authorized)
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        let store = harness.makeShellStore()
        let prodSession = try #require(harness.sessionFactory.recordedSessions.last)
        let ruleID = "game-server/api.latency.p99"
        prodSession.fakes.alerts.setResponse(.success(Self.makeRecoveredSnapshot(ruleID: ruleID)))

        // Deliver a stale notification whose payload still says state="firing" and value=1284.
        let handled = await store.handleNotificationPayload(Self.makeFiringPayload(ruleID: ruleID, state: "firing"))
        #expect(handled)

        let route = try #require(store.router.dashboardsPath.last)
        guard case .alertDetail(let targetRuleID, let targetWindow) = route else {
            Issue.record("Expected alertDetail route")
            return
        }

        let shouldForceRefresh = store.consumePendingAlertForceRefresh(for: targetRuleID)
        #expect(shouldForceRefresh)

        let detailStore = AlertDetailStore(
            ruleID: targetRuleID,
            initialTimeRange: targetWindow,
            alertService: prodSession.fakes.alerts,
            metricService: prodSession.fakes.metrics,
            logService: prodSession.fakes.logs,
            issueService: prodSession.fakes.issues,
            traceService: prodSession.fakes.traces,
            invalidateCacheOnInitialLoad: shouldForceRefresh
        )
        await detailStore.load(invalidateCache: shouldForceRefresh)

        #expect(prodSession.fakes.alerts.invalidateCacheCallCount >= 2)
        let loadedRule = try #require(detailStore.ruleState.value)
        #expect(loadedRule.status == .ok)
        #expect(loadedRule.state?.lastValue == 142.0)
    }

    private static func makeRecoveredSnapshot(ruleID: String) -> AlertsSnapshot {
        let recoveredTime = Self.windowTo.addingTimeInterval(600)
        return AlertsSnapshot(
            states: [
                AlertState(
                    ruleID: ruleID,
                    groupKey: "region=us-east-1",
                    status: .ok,
                    severity: .critical,
                    since: recoveredTime,
                    lastEvaluatedAt: recoveredTime,
                    lastValue: 142.0,
                    lastMessage: "recovered below threshold"
                )
            ],
            history: [
                AlertTransition(
                    id: 2,
                    ruleID: ruleID,
                    groupKey: "region=us-east-1",
                    transitionedAt: recoveredTime,
                    fromStatus: .firing,
                    toStatus: .ok,
                    value: 142.0,
                    summary: "recovered",
                    notified: true
                )
            ]
        )
    }

    @Test("Notification handled before unlock finds Keychain token stored with AfterFirstUnlockThisDeviceOnly")
    @MainActor
    func notificationHandledWhileLockedFindsKeychainCredentials() throws {
        let lockedKeychainClient = LockStateSimulatingKeychainClient()
        let keychainStore = ObserveKeychainStore(client: lockedKeychainClient)
        let harness = try PushShellHarness(
            credentialStore: keychainStore,
            initialAuthorizationStatus: .authorized
        )
        defer { harness.cleanup() }

        let secretToken = "obs_dev_after_first_unlock_token_987654321"
        let prodID = try harness.enrollServer(
            displayName: "prod",
            url: Self.prodURL,
            token: secretToken,
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )

        // Verify Keychain item was written with kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly.
        #expect(
            lockedKeychainClient.storedAccessibility(forAccount: prodID)
                == (kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String)
        )

        // Simulate device locked (after first unlock) when an incoming alert push launches Observe.
        lockedKeychainClient.setDeviceLocked(true)
        harness.pushBridge.didReceiveLaunchNotification(Self.makeFiringPayload())

        let store = harness.makeShellStore()

        #expect(store.rootRoute == .mainShell(activeServerID: prodID))
        #expect(store.activeServer?.id == prodID)
        #expect(
            store.router.dashboardsPath == [
                .alertDetail(
                    ruleID: "game-server/api.latency.p99",
                    timeRange: .absolute(from: Self.windowFrom, to: Self.windowTo)
                )
            ]
        )

        let session = try #require(harness.sessionFactory.recordedSessions.last)
        #expect(session.token == secretToken)
    }
}

/// Simulates iOS Keychain lock-state enforcement: while locked (after first unlock), items stored
/// with `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly` remain readable, whereas `WhenUnlocked`
/// items fail with `errSecInteractionNotAllowed`.
private final class LockStateSimulatingKeychainClient: KeychainClient, @unchecked Sendable {
    private struct StorageKey: Hashable {
        let service: String
        let account: String
    }

    private struct StoredItem {
        let data: Data
        let accessibility: String?
    }

    private let lock = NSLock()
    private var items: [StorageKey: StoredItem] = [:]
    private var deviceLocked: Bool = false

    func setDeviceLocked(_ locked: Bool) {
        lock.withLock { deviceLocked = locked }
    }

    func storedAccessibility(forAccount account: String) -> String? {
        lock.withLock {
            items.first(where: { $0.key.account == account })?.value.accessibility
        }
    }

    func add(_ attributes: [String: Any]) -> OSStatus {
        guard
            let service = attributes[kSecAttrService as String] as? String,
            let account = attributes[kSecAttrAccount as String] as? String,
            let data = attributes[kSecValueData as String] as? Data
        else {
            return errSecParam
        }
        let accessibility = attributes[kSecAttrAccessible as String] as? String
        let key = StorageKey(service: service, account: account)
        return lock.withLock {
            if items[key] != nil {
                return errSecDuplicateItem
            }
            items[key] = StoredItem(data: data, accessibility: accessibility)
            return errSecSuccess
        }
    }

    func copyMatching(_ query: [String: Any]) -> (status: OSStatus, result: AnyObject?) {
        guard
            let service = query[kSecAttrService as String] as? String,
            let account = query[kSecAttrAccount as String] as? String
        else {
            return (errSecParam, nil)
        }
        let key = StorageKey(service: service, account: account)
        return lock.withLock {
            guard let item = items[key] else {
                return (errSecItemNotFound, nil)
            }
            if deviceLocked {
                let allowedWhileLocked: Set<String> = [
                    kSecAttrAccessibleAfterFirstUnlock as String,
                    kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly as String,
                ]
                guard let accessibility = item.accessibility, allowedWhileLocked.contains(accessibility) else {
                    return (errSecInteractionNotAllowed, nil)
                }
            }
            return (errSecSuccess, item.data as NSData)
        }
    }

    func update(_ query: [String: Any], attributesToUpdate: [String: Any]) -> OSStatus {
        guard
            let service = query[kSecAttrService as String] as? String,
            let account = query[kSecAttrAccount as String] as? String,
            let data = attributesToUpdate[kSecValueData as String] as? Data
        else {
            return errSecParam
        }
        let key = StorageKey(service: service, account: account)
        let accessibility = attributesToUpdate[kSecAttrAccessible as String] as? String
        return lock.withLock {
            guard let existing = items[key] else {
                return errSecItemNotFound
            }
            items[key] = StoredItem(data: data, accessibility: accessibility ?? existing.accessibility)
            return errSecSuccess
        }
    }

    func delete(_ query: [String: Any]) -> OSStatus {
        guard
            let service = query[kSecAttrService as String] as? String,
            let account = query[kSecAttrAccount as String] as? String
        else {
            return errSecParam
        }
        let key = StorageKey(service: service, account: account)
        return lock.withLock {
            items.removeValue(forKey: key) != nil ? errSecSuccess : errSecItemNotFound
        }
    }
}
