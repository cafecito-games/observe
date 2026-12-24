// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftUI

/// Thread-safe task holder allowing ``AlertsStore/deinit`` to cancel active background tasks
/// without touching `@MainActor`-isolated state under Swift 6 strict concurrency.
internal final class AlertsStoreTaskBag: @unchecked Sendable {
    private let lock = NSLock()
    private var pollingTask: Task<Void, Never>?

    func replacePollingTask(_ task: Task<Void, Never>?) {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = pollingTask
            pollingTask = task
            return old
        }
        previous?.cancel()
    }

    func cancelAll() {
        replacePollingTask(nil)
    }

    deinit {
        cancelAll()
    }
}

/// `@MainActor @Observable` store owning the **Now** screen's live alert snapshot, per-rule
/// sparkline series, visibility/foreground-gated polling lifecycle, and Alert Detail navigation.
///
/// Depends strictly on ``AlertService`` and ``MetricService`` protocols (never ``ObserveClient``)
/// so APNs push delivery can sit behind ``AlertService`` without reshaping this screen.
@MainActor
@Observable
public final class AlertsStore {
    /// Default periodic refresh interval while the Now screen is visible and app is active.
    public static let defaultPollInterval: Duration = .seconds(15)

    /// Default transition history depth requested from `GET /v1/alerts` so "Resolved today"
    /// derives from the same snapshot without issuing a second API call.
    public static let defaultHistoryLimit: Int = 100

    public internal(set) var state: Loadable<AlertsSnapshot> = .idle
    public internal(set) var sparklines: [String: Loadable<[MetricSeries]>] = [:]
    public internal(set) var isRefreshing: Bool = false
    public internal(set) var lastRefreshedAt: Date?
    public internal(set) var isPollingActive: Bool = false
    public internal(set) var isVisible: Bool = false
    public internal(set) var isAppActive: Bool = true
    public internal(set) var refreshError: ObserveError?

    @ObservationIgnored internal let alertService: any AlertService
    @ObservationIgnored internal let metricService: any MetricService
    @ObservationIgnored internal let historyLimit: Int?
    @ObservationIgnored internal let pollInterval: Duration
    @ObservationIgnored internal let clock: ObserveClock
    @ObservationIgnored internal let calendar: Calendar
    @ObservationIgnored internal let timeZone: TimeZone
    @ObservationIgnored internal let locale: Locale
    @ObservationIgnored internal let sleep: NowPollingSleep
    @ObservationIgnored internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored internal let onSelectRule: (@MainActor (String, TimeRange) -> Void)?
    @ObservationIgnored internal let taskBag = AlertsStoreTaskBag()
    @ObservationIgnored internal var refreshGeneration: Int = 0
    @ObservationIgnored internal var isReenrollmentBlocked: Bool = false

    public init(
        alertService: any AlertService,
        metricService: any MetricService,
        historyLimit: Int? = AlertsStore.defaultHistoryLimit,
        pollInterval: Duration = AlertsStore.defaultPollInterval,
        now: @escaping ObserveClock = { Date() },
        calendar: Calendar = .autoupdatingCurrent,
        timeZone: TimeZone = .autoupdatingCurrent,
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        sleep: @escaping NowPollingSleep = { duration in
            try await Task.sleep(for: duration)
        },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onSelectRule: (@MainActor (String, TimeRange) -> Void)? = nil
    ) {
        self.alertService = alertService
        self.metricService = metricService
        self.historyLimit = historyLimit
        self.pollInterval = pollInterval
        self.clock = now
        self.calendar = calendar
        self.timeZone = timeZone
        self.locale = locale
        self.sleep = sleep
        self.onReenrollmentRequired = onReenrollmentRequired
        self.onSelectRule = onSelectRule
    }

    deinit {
        taskBag.cancelAll()
    }

    /// Derived presentation model for the current `.loaded` snapshot, or `nil` when not yet loaded.
    public var presentation: NowSnapshotPresentation? {
        guard let snapshot = state.value else {
            return nil
        }
        return NowSnapshotPresentation.build(
            from: snapshot,
            sparklines: sparklines,
            now: clock(),
            calendar: calendar,
            timeZone: timeZone,
            locale: locale
        )
    }

    /// Summary firing, pending, and healthy counts derived from the loaded snapshot.
    public var summaryCounts: NowSummaryCounts? {
        presentation?.counts
    }

    /// Firing alert rules ordered by severity then recency.
    public var firingRules: [NowAlertRuleItem] {
        presentation?.firing ?? []
    }

    /// Pending alert rules ordered by severity then recency.
    public var pendingRules: [NowAlertRuleItem] {
        presentation?.pending ?? []
    }

    /// Rules that transitioned from `.firing` to `.ok` today, ordered by severity then recency.
    public var resolvedToday: [NowResolvedItem] {
        presentation?.resolvedToday ?? []
    }

    /// Truthful status indicator reflecting real refresh and polling activity.
    public var liveIndicatorState: NowLiveIndicatorState {
        if isRefreshing {
            return .refreshing
        }
        if state.isFailed || refreshError != nil {
            return .error
        }
        if isPollingActive && state.isLoaded {
            return .live
        }
        if state.isLoaded {
            return .paused
        }
        return .idle
    }

    /// Formats the relative "refreshed X ago" caption against `referenceDate`.
    public func refreshedCaption(relativeTo referenceDate: Date? = nil) -> String {
        guard let lastRefreshedAt else {
            return isRefreshing ? "refreshing…" : "not yet refreshed"
        }
        let targetNow = referenceDate ?? clock()
        let relative = ObserveRelativeTimestampFormatter.format(
            lastRefreshedAt,
            relativeTo: targetNow,
            calendar: calendar,
            timeZone: timeZone,
            locale: locale
        )
        return "refreshed \(relative)"
    }

    /// Marks the Now screen visible, refreshes immediately when active, and starts periodic polling.
    public func onAppear() {
        let wasVisible = isVisible
        isVisible = true
        guard isAppActive, !isReenrollmentBlocked else {
            return
        }
        if !wasVisible || !isPollingActive {
            startPolling(triggerImmediateRefresh: true)
        }
    }

    /// Marks the Now screen not visible and immediately halts all polling and background refreshes.
    public func onDisappear() {
        isVisible = false
        stopPolling()
    }

    /// Updates app foreground/background state from `@Environment(\.observeEffectiveScenePhase)`
    /// (forwarding `scenePhase` on iOS and window visibility on macOS).
    public func handleScenePhaseChange(_ phase: ScenePhase) {
        setAppActive(phase == .active)
    }

    /// Explicitly updates foreground active state, stopping polling immediately on background and
    /// triggering an immediate foreground refresh + polling resumption when returning to active.
    public func setAppActive(_ active: Bool) {
        let wasActive = isAppActive
        isAppActive = active

        if !active {
            stopPolling()
            return
        }

        if isVisible && !isReenrollmentBlocked && (!wasActive || !isPollingActive) {
            startPolling(triggerImmediateRefresh: true)
        }
    }

    /// Performs a single alert snapshot refresh and fetches sparklines for firing and pending rules.
    public func refresh(invalidateCache: Bool = false) async {
        await performRefresh(
            invalidateCache: invalidateCache,
            showFullScreenLoadingIfNotLoaded: !state.isLoaded
        )
    }

    /// Handles manual pull-to-refresh: invalidates service caches, fetches fresh alerts and
    /// active-rule sparklines, updates `lastRefreshedAt`, and resets the poll cadence if active.
    public func pullToRefresh() async {
        isReenrollmentBlocked = false
        taskBag.cancelAll()
        await performRefresh(
            invalidateCache: true,
            showFullScreenLoadingIfNotLoaded: false
        )
        restartPollingIfEligible()
    }

    /// Retries loading after a failure by invalidating caches and transitioning through `.loading`.
    public func retry() async {
        isReenrollmentBlocked = false
        refreshError = nil
        taskBag.cancelAll()
        await performRefresh(
            invalidateCache: true,
            showFullScreenLoadingIfNotLoaded: true
        )
        restartPollingIfEligible()
    }

    private func restartPollingIfEligible() {
        if isVisible && isAppActive && !isReenrollmentBlocked {
            startPolling(triggerImmediateRefresh: false)
        } else {
            isPollingActive = false
        }
    }

    /// Opens Alert Detail for a firing or pending rule, preserving grouped instance identity when present.
    public func selectRule(_ item: NowAlertRuleItem) {
        onSelectRule?(item.id, item.alertWindow)
    }

    /// Opens Alert Detail for a resolved-today rule, preserving grouped instance identity when present.
    public func selectResolved(_ item: NowResolvedItem) {
        let trimmedGroup = item.groupKey?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let targetID = trimmedGroup.isEmpty ? item.ruleID : "\(item.ruleID):\(trimmedGroup)"
        onSelectRule?(targetID, item.alertWindow)
    }

    /// Explicitly requests re-enrolment for a terminal authentication or pinning error.
    public func triggerReenrollment(for error: ObserveError) {
        isReenrollmentBlocked = true
        stopPolling()
        onReenrollmentRequired?(error)
    }

    internal func startPolling(triggerImmediateRefresh: Bool) {
        guard isVisible, isAppActive, !isReenrollmentBlocked else {
            stopPolling()
            return
        }

        isPollingActive = true
        let task = Task { [weak self] in
            guard let self else {
                return
            }
            await self.runPollingLoop(triggerImmediateRefresh: triggerImmediateRefresh)
        }
        taskBag.replacePollingTask(task)
    }

    internal func stopPolling() {
        isPollingActive = false
        taskBag.cancelAll()
    }

    private func runPollingLoop(triggerImmediateRefresh: Bool) async {
        if triggerImmediateRefresh {
            await performRefresh(
                invalidateCache: false,
                showFullScreenLoadingIfNotLoaded: !state.isLoaded
            )
        }

        while !Task.isCancelled && isVisible && isAppActive && !isReenrollmentBlocked {
            do {
                try await sleep(pollInterval)
            } catch {
                break
            }

            guard !Task.isCancelled, isVisible, isAppActive, !isReenrollmentBlocked else {
                break
            }

            await performRefresh(
                invalidateCache: false,
                showFullScreenLoadingIfNotLoaded: false
            )
        }

        if !isVisible || !isAppActive || isReenrollmentBlocked {
            isPollingActive = false
        }
    }
}
