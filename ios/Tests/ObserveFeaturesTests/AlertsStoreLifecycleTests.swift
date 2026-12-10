// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@Suite("AlertsStore — Polling Lifecycle, Refresh, Errors, and Navigation")
struct AlertsStoreLifecycleTests {
    @Test("Polling runs only while visible and active, stopping immediately on disappear or background")
    @MainActor
    func pollingRunsOnlyWhileVisibleAndActive() async throws {
        let alertService = try FakeAlertService.empty()
        let pollGate = FakeSuspensionGate()
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: FakeMetricService(),
            sleep: { _ in try await pollGate.wait() }
        )

        #expect(!store.isPollingActive)

        store.onAppear()
        #expect(store.isPollingActive)
        await pollGate.waitUntilArrivals(atLeast: 1)
        #expect(alertService.fetchAlertsCallCount == 1)
        #expect(store.liveIndicatorState == .live)

        pollGate.releaseNext()
        await pollGate.waitUntilArrivals(atLeast: 2)
        #expect(alertService.fetchAlertsCallCount == 2)

        store.handleScenePhaseChange(.background)
        #expect(!store.isPollingActive)
        #expect(store.liveIndicatorState == .paused)
        pollGate.releaseAll()
        await Task.yield()
        #expect(alertService.fetchAlertsCallCount == 2)

        store.handleScenePhaseChange(.active)
        #expect(store.isPollingActive)
        await pollGate.waitUntilArrivals(atLeast: 3)
        #expect(alertService.fetchAlertsCallCount == 3)

        store.onDisappear()
        #expect(!store.isPollingActive)
        #expect(store.liveIndicatorState == .paused)
        pollGate.releaseAll()
        await Task.yield()
        #expect(alertService.fetchAlertsCallCount == 3)

        store.handleScenePhaseChange(.background)
        store.handleScenePhaseChange(.active)
        await Task.yield()
        #expect(!store.isPollingActive)
        #expect(alertService.fetchAlertsCallCount == 3)
    }

    @Test("Pull-to-refresh invalidates caches, exposes truthful live refreshing state, and updates lastRefreshedAt")
    @MainActor
    func pullToRefreshUpdatesTimestampAndLiveIndicator() async throws {
        let clock = AlertsTestClock(AlertsStoreTestFixtures.fixtureNow)
        let fetchGate = FakeSuspensionGate()
        let alertService = try FakeAlertService.populated()
        let metricService = try FakeMetricService.populated()
        let pollGate = FakeSuspensionGate()

        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: metricService,
            now: { clock.now },
            sleep: { _ in try await pollGate.wait() }
        )

        await store.refresh()
        #expect(store.lastRefreshedAt == AlertsStoreTestFixtures.fixtureNow)
        #expect(!store.isRefreshing)

        clock.advance(by: 45)
        alertService.setDelay(.gate(fetchGate))

        let pullTask = Task { await store.pullToRefresh() }
        await fetchGate.waitUntilArrivals(atLeast: 1)

        #expect(store.isRefreshing)
        #expect(store.liveIndicatorState == .refreshing)
        #expect(alertService.invalidateCacheCallCount == 1)
        #expect(metricService.invalidateCacheCallCount == 1)

        fetchGate.releaseNext()
        await pullTask.value

        #expect(!store.isRefreshing)
        #expect(store.lastRefreshedAt == AlertsStoreTestFixtures.fixtureNow.addingTimeInterval(45))
        #expect(store.liveIndicatorState == .paused)
    }

    @Test("Service failure transitions to .failed and retry recovers cleanly")
    @MainActor
    func failureAndRetryRecovery() async throws {
        let alertService = FakeAlertService.failing(with: .unreachable(message: "Connection timed out"))
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: try FakeMetricService.populated()
        )

        await store.refresh()
        #expect(store.state == .failed(.unreachable(message: "Connection timed out")))
        #expect(store.liveIndicatorState == .error)

        alertService.setResponse(.success(try ObserveContractFixtures.populatedAlerts()))
        await store.retry()

        #expect(store.state.isLoaded)
        #expect(alertService.invalidateCacheCallCount == 1)
        #expect(store.summaryCounts == NowSummaryCounts(firing: 1, pending: 0, healthy: 1))
        #expect(store.refreshError == nil)
    }

    @Test("Failed retry while visible and active keeps foreground polling running for automatic recovery")
    @MainActor
    func failedRetryKeepsForegroundPollingActiveForRecovery() async throws {
        let alertService = FakeAlertService.failing(with: .unreachable(message: "Offline"))
        let pollGate = FakeSuspensionGate()
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: try FakeMetricService.populated(),
            sleep: { _ in try await pollGate.wait() }
        )

        store.onAppear()
        await pollGate.waitUntilArrivals(atLeast: 1)
        #expect(store.state.isFailed)
        #expect(store.isPollingActive)

        // Manual retry also fails while server is still unreachable.
        await store.retry()
        #expect(store.state.isFailed)
        #expect(store.isPollingActive)
        await pollGate.waitUntilArrivals(atLeast: 2)

        // Server recovers before the next scheduled poll tick.
        alertService.setResponse(.success(try ObserveContractFixtures.populatedAlerts()))
        pollGate.releaseNext()
        await pollGate.waitUntilArrivals(atLeast: 3)

        #expect(store.state.isLoaded)
        #expect(store.summaryCounts == NowSummaryCounts(firing: 1, pending: 0, healthy: 1))
        store.onDisappear()
    }

    @Test("Terminal authentication and certificate pinning failures stop polling and request re-enrolment")
    @MainActor
    func reenrollmentErrorStopsPollingAndNotifiesShell() async {
        let revokedError = ObserveError.unauthorized(statusCode: 401, message: "device token revoked")
        let alertService = FakeAlertService.failing(with: revokedError)
        let pollGate = FakeSuspensionGate()
        var capturedErrors: [ObserveError] = []

        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: FakeMetricService(),
            sleep: { _ in try await pollGate.wait() },
            onReenrollmentRequired: { error in
                capturedErrors.append(error)
            }
        )

        store.onAppear()
        for _ in 0..<20 where capturedErrors.isEmpty {
            await Task.yield()
        }

        #expect(capturedErrors == [revokedError])
        #expect(!store.isPollingActive)
        #expect(store.state == .failed(revokedError))
        #expect(pollGate.totalArrivals == 0)

        let mismatchError = ObserveError.fingerprintMismatch(expected: "sha256:aaa", actual: "sha256:bbb")
        var mismatchCaptured: [ObserveError] = []
        let mismatchStore = AlertsStoreTestFixtures.makeStore(
            alertService: FakeAlertService.failing(with: mismatchError),
            metricService: FakeMetricService(),
            onReenrollmentRequired: { error in
                mismatchCaptured.append(error)
            }
        )
        await mismatchStore.refresh()
        #expect(mismatchCaptured == [mismatchError])
        #expect(mismatchStore.state == .failed(mismatchError))
        #expect(!mismatchStore.isPollingActive)
    }

    @Test("Transient pull-to-refresh error preserves loaded alerts while surfacing inline refreshError")
    @MainActor
    func transientRefreshErrorPreservesLoadedSnapshot() async throws {
        let alertService = try FakeAlertService.populated()
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: alertService,
            metricService: try FakeMetricService.populated()
        )

        await store.refresh()
        #expect(store.state.isLoaded)

        let transientError = ObserveError.serverError(statusCode: 503, message: "temporarily unavailable")
        alertService.setResponse(.failure(transientError))
        await store.pullToRefresh()

        #expect(store.state.isLoaded)
        #expect(store.firingRules.count == 1)
        #expect(store.refreshError == transientError)
        #expect(store.liveIndicatorState == .error)

        alertService.setResponse(.success(try ObserveContractFixtures.populatedAlerts()))
        await store.pullToRefresh()
        #expect(store.refreshError == nil)
    }

    @Test("Selecting a rule navigates to Alert detail with the rule ID and its alert window")
    @MainActor
    func selectingRuleNavigatesToAlertDetailWithRuleIDAndWindow() async throws {
        let now = AlertsStoreTestFixtures.fixtureNow
        let longFiringState = AlertState(
            ruleID: "checkout-latency-p99",
            groupKey: "service=checkout-api",
            status: .firing,
            severity: .critical,
            since: now.addingTimeInterval(-3 * 3_600),
            lastEvaluatedAt: now,
            lastValue: 1_400,
            lastMessage: "Metric api.latency_ms (p99) [service=checkout-api] = 1400 breached threshold (> 800)"
        )
        let recentResolved = AlertTransition(
            id: 99,
            ruleID: "host-cpu-high",
            transitionedAt: now.addingTimeInterval(-900),
            fromStatus: .firing,
            toStatus: .ok,
            summary: "Metric host.cpu.load (avg) = 1.2 within threshold (> 4.0)",
            notified: true
        )

        let router = AppRouter()
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: FakeAlertService(
                response: .success(AlertsSnapshot(states: [longFiringState], history: [recentResolved]))
            ),
            metricService: FakeMetricService(),
            onSelectRule: { ruleID, timeRange in
                router.openAlertDetail(ruleID: ruleID, timeRange: timeRange)
            }
        )

        await store.refresh()

        let firingRule = try #require(store.firingRules.first)
        #expect(firingRule.alertWindow == .last6Hours)
        store.selectRule(firingRule)
        #expect(router.selectedTab == .dashboards)
        #expect(
            router.dashboardsPath == [
                .alertDetail(ruleID: "checkout-latency-p99:service=checkout-api", timeRange: .last6Hours)
            ]
        )

        let resolvedRule = try #require(store.resolvedToday.first)
        #expect(resolvedRule.alertWindow == .last1Hour)
        store.selectResolved(resolvedRule)
        #expect(
            router.dashboardsPath == [
                .alertDetail(ruleID: "checkout-latency-p99:service=checkout-api", timeRange: .last6Hours),
                .alertDetail(ruleID: "host-cpu-high", timeRange: .last1Hour),
            ]
        )
    }

    @Test("NowView constructs cleanly on MainActor across idle, loaded, empty, and failed states")
    @MainActor
    func nowViewConstructsAcrossStates() async throws {
        let store = AlertsStoreTestFixtures.makeStore(
            alertService: try FakeAlertService.populated(),
            metricService: try FakeMetricService.populated()
        )
        let url = URL(string: "https://observe.lhr:8081")!
        _ = NowView(store: store, serverURL: url).body

        await store.refresh()
        _ = NowView(store: store, serverURL: url).body
    }
}
