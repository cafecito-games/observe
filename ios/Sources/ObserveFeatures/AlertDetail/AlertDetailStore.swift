// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// Thread-safe task bag allowing ``AlertDetailStore/deinit`` to cancel active background tasks
/// without touching `@MainActor`-isolated state under Swift 6 strict concurrency.
internal final class AlertDetailTaskBag: @unchecked Sendable {
    private struct Entry {
        let id: UUID
        let task: Task<Void, Never>
    }

    private let lock = NSLock()
    private var entries: [String: Entry] = [:]

    func hasActiveTask(forKey key: String) -> Bool {
        lock.withLock { entries[key] != nil }
    }

    @discardableResult
    func replaceTask(_ task: Task<Void, Never>?, forKey key: String, id: UUID = UUID()) -> UUID {
        let previous: Task<Void, Never>? = lock.withLock {
            let old = entries[key]?.task
            if let task {
                entries[key] = Entry(id: id, task: task)
            } else {
                entries.removeValue(forKey: key)
            }
            return old
        }
        previous?.cancel()
        return id
    }

    func clearTask(forKey key: String, id: UUID) {
        lock.withLock {
            if entries[key]?.id == id {
                entries.removeValue(forKey: key)
            }
        }
    }

    func cancelAll() {
        let active: [Task<Void, Never>] = lock.withLock {
            let all = entries.values.map(\.task)
            entries.removeAll()
            return all
        }
        for task in active {
            task.cancel()
        }
    }

    deinit {
        cancelAll()
    }
}

internal struct AlertBaselineCacheKey: Sendable, Hashable {
    let metricName: String
    let aggregation: MetricAggregation
    let filters: [String: String]
}

/// `@MainActor @Observable` store owning the Alert Detail screen's rule metadata, time-series chart,
/// rule state timeline, current/peak/baseline statistics, and independently ``Loadable`` correlations.
///
/// Can be initialized from `(ruleID, initialTimeRange)` alone so push notification deep links load
/// directly without visiting the Now screen.
@MainActor
@Observable
public final class AlertDetailStore {
    /// Default alert transition history limit requested to reconstruct timelines up to 7 days.
    public static let defaultHistoryLimit: Int = 200
    /// Default limit for correlated error log fetches.
    public static let defaultCorrelatedLogsLimit: Int = 100
    /// Default limit for correlated issue list fetches.
    public static let defaultCorrelatedIssuesLimit: Int = 50
    /// Default limit for correlated transaction fetches used to identify the slowest trace.
    public static let defaultCorrelatedTransactionsLimit: Int = 50

    public let ruleID: String
    public internal(set) var activeTimeRange: TimeRange
    public internal(set) var referenceDate: Date
    public internal(set) var ruleState: Loadable<AlertRuleDetailSnapshot> = .idle
    public internal(set) var series: Loadable<AlertDetailSeriesState> = .idle
    public internal(set) var correlatedLogs: Loadable<AlertCorrelatedLogs> = .idle
    public internal(set) var correlatedIssue: Loadable<IssueGroup?> = .idle
    public internal(set) var slowestTrace: Loadable<AlertCorrelatedTrace?> = .idle
    public internal(set) var isRefreshing: Bool = false

    @ObservationIgnored internal let alertService: any AlertService
    @ObservationIgnored internal let metricService: any MetricService
    @ObservationIgnored internal let logService: any LogService
    @ObservationIgnored internal let issueService: any IssueService
    @ObservationIgnored internal let traceService: any TraceService
    @ObservationIgnored internal let historyLimit: Int?
    @ObservationIgnored internal let clock: ObserveClock
    @ObservationIgnored internal let calendar: Calendar
    @ObservationIgnored internal let timeZone: TimeZone
    @ObservationIgnored internal let locale: Locale
    @ObservationIgnored internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored internal let onOpenLogs: (@MainActor (LogScope) -> Void)?
    @ObservationIgnored internal let onOpenIssue: (@MainActor (String, TimeRange) -> Void)?
    @ObservationIgnored internal let onOpenTrace: (@MainActor (String, TimeRange) -> Void)?
    @ObservationIgnored internal let taskBag = AlertDetailTaskBag()

    @ObservationIgnored internal var ruleGeneration: Int = 0
    @ObservationIgnored internal var seriesGeneration: Int = 0
    @ObservationIgnored internal var logsGeneration: Int = 0
    @ObservationIgnored internal var issueGeneration: Int = 0
    @ObservationIgnored internal var traceGeneration: Int = 0
    @ObservationIgnored internal var hasStartedInitialLoad: Bool = false
    @ObservationIgnored internal var isReenrollmentBlocked: Bool = false
    @ObservationIgnored internal var cachedBaselineKey: AlertBaselineCacheKey?
    @ObservationIgnored internal var cachedBaselineSamples: [Double]?

    public init(
        ruleID: String,
        initialTimeRange: TimeRange = .last1Hour,
        alertService: any AlertService,
        metricService: any MetricService,
        logService: any LogService,
        issueService: any IssueService,
        traceService: any TraceService,
        historyLimit: Int? = AlertDetailStore.defaultHistoryLimit,
        now: @escaping ObserveClock = { Date() },
        calendar: Calendar = .autoupdatingCurrent,
        timeZone: TimeZone = .autoupdatingCurrent,
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onOpenLogs: (@MainActor (LogScope) -> Void)? = nil,
        onOpenIssue: (@MainActor (String, TimeRange) -> Void)? = nil,
        onOpenTrace: (@MainActor (String, TimeRange) -> Void)? = nil
    ) {
        self.ruleID = ruleID
        self.activeTimeRange = initialTimeRange
        self.referenceDate = now()
        self.alertService = alertService
        self.metricService = metricService
        self.logService = logService
        self.issueService = issueService
        self.traceService = traceService
        self.historyLimit = historyLimit
        self.clock = now
        self.calendar = calendar
        self.timeZone = timeZone
        self.locale = locale
        self.onReenrollmentRequired = onReenrollmentRequired
        self.onOpenLogs = onOpenLogs
        self.onOpenIssue = onOpenIssue
        self.onOpenTrace = onOpenTrace
    }

    deinit {
        taskBag.cancelAll()
    }

    /// Resolved `[from, to]` bounds for ``activeTimeRange`` anchored to ``referenceDate``.
    public var activeWindowBounds: ClosedRange<Date> {
        let params = activeTimeRange.queryParameters(now: referenceDate)
        return params.from...params.to
    }

    /// Contiguous rule state timeline reconstructed across ``activeWindowBounds``.
    public var timeline: AlertStateTimeline? {
        guard let detail = ruleState.value else {
            return nil
        }
        let bounds = activeWindowBounds
        return AlertDetailTimelineBuilder.build(
            transitions: detail.transitions,
            currentState: detail.state,
            windowStart: bounds.lowerBound,
            windowEnd: bounds.upperBound
        )
    }

    /// Triggers initial load on first appearance and resumes any section left `.idle`/`.loading`
    /// after a prior ``onDisappear()`` cancellation.
    public func onAppear() {
        guard !isReenrollmentBlocked, !taskBag.hasActiveTask(forKey: "primary") else {
            return
        }
        if !hasStartedInitialLoad || ruleState.isIdle || ruleState.isLoading {
            hasStartedInitialLoad = true
            launchTrackedTask(forKey: "primary") { store in
                await store.load()
            }
            return
        }
        if ruleState.isLoaded && hasIncompleteSections {
            launchTrackedTask(forKey: "primary") { store in
                await store.resumeIncompleteSections()
            }
        }
    }

    private var hasIncompleteSections: Bool {
        series.isIdle || series.isLoading
            || correlatedLogs.isIdle || correlatedLogs.isLoading
            || correlatedIssue.isIdle || correlatedIssue.isLoading
            || slowestTrace.isIdle || slowestTrace.isLoading
    }

    internal func launchTrackedTask(
        forKey key: String,
        operation: @escaping @MainActor (AlertDetailStore) async -> Void
    ) {
        let taskID = UUID()
        let bag = taskBag
        let task = Task<Void, Never> { [weak self] in
            defer { bag.clearTask(forKey: key, id: taskID) }
            guard let self else {
                return
            }
            await operation(self)
        }
        taskBag.replaceTask(task, forKey: key, id: taskID)
    }

    /// Cancels all in-flight tasks when the screen disappears.
    public func onDisappear() {
        taskBag.cancelAll()
    }

    /// Loads rule metadata/state, then launches series and all three correlations independently.
    public func load(invalidateCache: Bool = false) async {
        hasStartedInitialLoad = true
        await performFullLoad(invalidateCache: invalidateCache)
    }

    /// Pull-to-refresh entry point invalidating service caches and reloading all sections.
    public func pullToRefresh() async {
        isReenrollmentBlocked = false
        taskBag.cancelAll()
        await performFullLoad(invalidateCache: true)
    }

    /// Retries the full alert detail load after a rule-level failure.
    public func retryAll() async {
        isReenrollmentBlocked = false
        taskBag.cancelAll()
        await performFullLoad(invalidateCache: true)
    }

    /// Switches the active time range, cancelling stale in-flight queries and re-querying both
    /// the series (with the new range's default step) and all three correlations.
    public func selectTimeRange(_ newRange: TimeRange) {
        guard newRange != activeTimeRange || !ruleState.isLoaded else {
            return
        }
        activeTimeRange = newRange
        referenceDate = clock()
        taskBag.cancelAll()
        launchTrackedTask(forKey: "primary") { store in
            await store.reloadForCurrentTimeRange()
        }
    }

    /// Async variant of ``selectTimeRange(_:)`` useful for deterministic awaiting in tests.
    public func setTimeRange(_ newRange: TimeRange) async {
        guard newRange != activeTimeRange || !ruleState.isLoaded else {
            return
        }
        activeTimeRange = newRange
        referenceDate = clock()
        taskBag.cancelAll()
        await reloadForCurrentTimeRange()
    }
}

extension AlertDetailStore {
    /// Retries only the metric series query without disturbing already-loaded correlations.
    public func retrySeries() async {
        guard let detail = ruleState.value else {
            await retryAll()
            return
        }
        await metricService.invalidateCache()
        cachedBaselineKey = nil
        cachedBaselineSamples = nil
        seriesGeneration += 1
        await runSeriesLoad(
            detail: detail,
            timeRange: activeTimeRange,
            anchorDate: referenceDate,
            generation: seriesGeneration,
            invalidateBaselineCache: true
        )
    }

    /// Retries only the correlated logs query without disturbing the chart or other correlations.
    public func retryCorrelatedLogs() async {
        guard let detail = ruleState.value else {
            await retryAll()
            return
        }
        await logService.invalidateCache()
        logsGeneration += 1
        await runLogsLoad(detail: detail, timeRange: activeTimeRange, generation: logsGeneration)
    }

    /// Retries only the correlated issue query without disturbing the chart or other correlations.
    public func retryCorrelatedIssue() async {
        guard let detail = ruleState.value else {
            await retryAll()
            return
        }
        await issueService.invalidateCache()
        issueGeneration += 1
        await runIssueLoad(
            detail: detail,
            timeRange: activeTimeRange,
            anchorDate: referenceDate,
            generation: issueGeneration
        )
    }

    /// Retries only the slowest trace query without disturbing the chart or other correlations.
    public func retrySlowestTrace() async {
        guard let detail = ruleState.value else {
            await retryAll()
            return
        }
        await traceService.invalidateCache()
        traceGeneration += 1
        await runTraceLoad(detail: detail, timeRange: activeTimeRange, generation: traceGeneration)
    }

    /// Schedules an independent single-section retry from SwiftUI button callbacks.
    public func triggerSeriesRetry() {
        launchTrackedTask(forKey: "series") { store in
            await store.retrySeries()
        }
    }

    /// Schedules an independent correlated logs retry from SwiftUI button callbacks.
    public func triggerCorrelatedLogsRetry() {
        launchTrackedTask(forKey: "logs") { store in
            await store.retryCorrelatedLogs()
        }
    }

    /// Schedules an independent correlated issue retry from SwiftUI button callbacks.
    public func triggerCorrelatedIssueRetry() {
        launchTrackedTask(forKey: "issue") { store in
            await store.retryCorrelatedIssue()
        }
    }

    /// Schedules an independent slowest trace retry from SwiftUI button callbacks.
    public func triggerSlowestTraceRetry() {
        launchTrackedTask(forKey: "trace") { store in
            await store.retrySlowestTrace()
        }
    }

    /// Opens the scoped Logs view carrying the active alert ``TimeRange`` and rule filters.
    public func openCorrelatedLogs() {
        if let loaded = correlatedLogs.value {
            onOpenLogs?(loaded.scope)
            return
        }
        guard let detail = ruleState.value else {
            return
        }
        onOpenLogs?(makeLogScope(for: detail, timeRange: activeTimeRange))
    }

    /// Opens Issue Detail for the correlated issue carrying the active alert ``TimeRange``.
    public func openCorrelatedIssue() {
        guard let maybeIssue = correlatedIssue.value, let issue = maybeIssue else {
            return
        }
        onOpenIssue?(issue.groupID, activeTimeRange)
    }

    /// Opens Trace Detail for the slowest trace carrying the active alert ``TimeRange``.
    public func openSlowestTrace() {
        guard let maybeTrace = slowestTrace.value, let trace = maybeTrace else {
            return
        }
        onOpenTrace?(trace.traceID, activeTimeRange)
    }

    /// Explicitly requests re-enrollment for a terminal authentication or certificate pinning error.
    public func triggerReenrollment(for error: ObserveError) {
        guard !isReenrollmentBlocked else {
            return
        }
        isReenrollmentBlocked = true
        taskBag.cancelAll()
        onReenrollmentRequired?(error)
    }
}
