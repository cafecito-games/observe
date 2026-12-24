// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftUI

/// `@MainActor @Observable` per-board dashboard runtime executing deduplicated ``DashboardQueryPlan``
/// requests with a board-wide six-request unary concurrency cap, bounded live SSE `log_stream`
/// lifecycle (at most two streams per board), visibility/foreground-gated refresh cadence,
/// last-good data preservation, and atomic catalog revision updates.
///
/// Consumes ``DashboardCatalogStore``, ``DashboardQueryPlanner``, and service protocols from
/// ``ObserveServiceContainer`` without embedding screen-specific stores.
@MainActor
@Observable
public final class DashboardStore {
    /// Default periodic refresh interval applied when a board omits or has an invalid `refresh`.
    public nonisolated static let defaultRefreshInterval: TimeInterval = 30
    /// Board-wide maximum number of simultaneous unary telemetry requests (metric discovery,
    /// plan queries, widget retries, and issue-sparkline detail fetches combined).
    public nonisolated static let maxConcurrentUnaryRequests: Int = 6
    /// Maximum number of simultaneous live SSE `log_stream` subscriptions allowed per open board.
    public nonisolated static let maxActiveLogStreams: Int = DashboardQueryPlanner.maxLogStreamWidgets
    /// Default upper bound on projected rows per `issue_list` widget for 24-hour sparkline fetches.
    public nonisolated static let defaultMaxIssueSparklineRows: Int = 25

    // MARK: - Observable State

    public internal(set) var boardID: DashboardCatalogID
    public internal(set) var catalogEntry: DashboardCatalogEntry?
    public internal(set) var documentState: Loadable<DashboardDocument> = .idle
    public internal(set) var activeDocument: DashboardDocument?
    public internal(set) var documentRefreshError: ObserveError?
    public internal(set) var isDocumentRefreshing: Bool = false

    public internal(set) var viewerState: DashboardViewerState
    public internal(set) var glanceVisibleSectionIDs: Set<String>?
    public internal(set) var requiresAlertsEvidence: Bool = false
    public internal(set) var refreshPolicy: DashboardRefreshPolicy = .normal

    public internal(set) var plan: DashboardQueryPlan?
    public internal(set) var requestStates: [DashboardRequestKey: DashboardRequestEntryState] = [:]
    public internal(set) var widgetStates: [DashboardWidgetPosition: DashboardWidgetRuntimeState] = [:]
    public internal(set) var tableSortOverrides: [DashboardWidgetPosition: TableSortState] = [:]
    public internal(set) var issueSparklines: [String: IssueSparklineState] = [:]
    public internal(set) var metricDiscovery: DashboardMetricDiscovery = DashboardMetricDiscovery()
    public internal(set) var metricDiscoveryError: ObserveError?

    public internal(set) var refreshError: ObserveError?
    public internal(set) var lastRefreshedAt: Date?
    public internal(set) var isRefreshing: Bool = false
    public internal(set) var isPollingActive: Bool = false
    public internal(set) var isLiveUpdatesPaused: Bool = false
    public internal(set) var isVisible: Bool = false
    public internal(set) var isAppActive: Bool = true
    public internal(set) var isReenrollmentBlocked: Bool = false

    // MARK: - Dependencies & Internal Runtime Coordination

    @ObservationIgnored internal let catalogStore: DashboardCatalogStore
    @ObservationIgnored internal let services: ObserveServiceContainer
    @ObservationIgnored internal let clock: ObserveClock
    @ObservationIgnored internal let sleep: DashboardSleepClosure
    @ObservationIgnored internal let streamReconnectSleep: DashboardSleepClosure
    @ObservationIgnored internal let streamReconnectPolicy: LogTailReconnectPolicy
    @ObservationIgnored internal let randomUnit: DashboardRandomUnitClosure
    @ObservationIgnored internal let planCompiler: DashboardPlanCompiler
    @ObservationIgnored internal let alertHistoryLimit: Int?
    @ObservationIgnored internal let sparklineEventLimit: Int
    @ObservationIgnored internal let maxIssueSparklineRows: Int
    @ObservationIgnored internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored internal let taskBag = DashboardStoreTaskBag()
    @ObservationIgnored internal let unaryLimiter: DashboardUnaryConcurrencyLimiter

    @ObservationIgnored internal var refreshGeneration: UInt64 = 0
    @ObservationIgnored internal var streamGeneration: UInt64 = 0
    @ObservationIgnored internal var hasActiveSession: Bool = false
    @ObservationIgnored internal var lastGoodWidgets: [DashboardWidgetPosition: LastGoodWidgetRecord] = [:]
    @ObservationIgnored internal var lastGoodDiagramBindings: [DiagramBindingCacheKey: LastGoodDiagramBindingRecord] =
        [:]
    @ObservationIgnored internal var cachedDiscoveryUnscoped: [MetricNameInfo]?
    @ObservationIgnored internal var cachedDiscoveryByProject: [String: [MetricNameInfo]] = [:]
    @ObservationIgnored internal var activeStreamStates: [CanonicalLogStreamRequest: StreamRuntimeState] = [:]
    @ObservationIgnored internal var excessStreamKeys: Set<CanonicalLogStreamRequest> = []
    @ObservationIgnored internal var visibleIssueGroupFilter: Set<String>?
    @ObservationIgnored internal var isViewerVisible: Bool = false
    @ObservationIgnored internal var isGlanceVisible: Bool = false
    @ObservationIgnored internal var onBoardSwitchObserver: (@MainActor () -> Void)?
    @ObservationIgnored internal var onReenrollmentObserver: (@MainActor (ObserveError) -> Void)?

    public init(
        boardID: DashboardCatalogID,
        catalogStore: DashboardCatalogStore,
        services: ObserveServiceContainer,
        initialViewerState: DashboardViewerState = DashboardViewerState(),
        refreshPolicy: DashboardRefreshPolicy = .normal,
        alertHistoryLimit: Int? = AlertsStore.defaultHistoryLimit,
        sparklineEventLimit: Int = IssueSparklineBuilder.defaultEventLimit,
        maxIssueSparklineRows: Int = DashboardStore.defaultMaxIssueSparklineRows,
        streamReconnectPolicy: LogTailReconnectPolicy = .default,
        now: @escaping ObserveClock = { Date() },
        sleep: @escaping DashboardSleepClosure = { duration in
            try await Task.sleep(for: duration)
        },
        streamReconnectSleep: @escaping DashboardSleepClosure = { duration in
            try await Task.sleep(for: duration)
        },
        randomUnit: @escaping DashboardRandomUnitClosure = { Double.random(in: 0...1) },
        planCompiler: @escaping DashboardPlanCompiler = { document, viewerState, metricDiscovery, compileNow in
            DashboardQueryPlanner.compile(
                document: document,
                viewerState: viewerState,
                metricDiscovery: metricDiscovery,
                now: compileNow
            )
        },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.boardID = boardID
        self.catalogStore = catalogStore
        self.services = services
        self.viewerState = initialViewerState
        self.refreshPolicy = refreshPolicy
        self.alertHistoryLimit = alertHistoryLimit
        self.sparklineEventLimit = max(1, sparklineEventLimit)
        self.maxIssueSparklineRows = max(1, maxIssueSparklineRows)
        self.streamReconnectPolicy = streamReconnectPolicy
        self.clock = now
        self.sleep = sleep
        self.streamReconnectSleep = streamReconnectSleep
        self.randomUnit = randomUnit
        self.planCompiler = planCompiler
        self.onReenrollmentRequired = onReenrollmentRequired
        self.unaryLimiter = DashboardUnaryConcurrencyLimiter(
            maxPermits: DashboardStore.maxConcurrentUnaryRequests
        )

        syncFromCatalog(triggerExecutionIfChanged: false)
    }

    deinit {
        taskBag.cancelAll()
    }

    // MARK: - Derived State

    /// Published server revision for the currently rendered document, or `nil` for local/built-in boards.
    public var activeRevision: Int64? {
        catalogEntry?.revision
    }

    /// Effective periodic refresh interval in seconds after applying ``refreshPolicy``, or `nil` when disabled.
    public var effectiveRefreshInterval: TimeInterval? {
        let documentInterval: TimeInterval?
        if let plan {
            documentInterval = plan.refreshInterval
        } else if let document = activeDocument {
            let rawRefresh = document.refresh.isEmpty ? DashboardDocument.defaultRefresh : document.refresh
            documentInterval = DashboardDurationParser.parsePositiveDuration(rawRefresh)
        } else {
            documentInterval = nil
        }
        return refreshPolicy.effectiveInterval(documentInterval: documentInterval)
    }

    /// Currently active (running) `log_stream` request keys on this board.
    public var activeLogStreamKeys: [CanonicalLogStreamRequest] {
        guard let plan else {
            return []
        }
        return plan.streamRequests.compactMap { key in
            guard case .logStream(let request) = key,
                !excessStreamKeys.contains(request),
                let state = activeStreamStates[request],
                state.isTaskRunning
            else {
                return nil
            }
            return request
        }
    }

    /// Shared board-level alerts load state when the active plan queries `GET /v1/alerts`.
    public var alertsRequestState: Loadable<AlertsSnapshot>? {
        guard let entry = requestStates[.alerts(CanonicalAlertRequest())] else {
            return nil
        }
        return entry.loadState.flatMap { payload in
            if case .alerts(let snapshot) = payload {
                return .loaded(snapshot)
            }
            return .idle
        }
    }

    /// Returns the runtime state for the widget at `position`, if compiled.
    public func widgetState(at position: DashboardWidgetPosition) -> DashboardWidgetRuntimeState? {
        widgetStates[position]
    }

    /// Returns the active user sort override for a `table` widget at `position`, if any.
    public func tableSortOverride(at position: DashboardWidgetPosition) -> TableSortState? {
        tableSortOverrides[position]
    }

    /// Updates or clears the active user sort override for a `table` widget at `position`.
    public func setTableSortOverride(_ sortState: TableSortState?, at position: DashboardWidgetPosition) {
        if let sortState {
            tableSortOverrides[position] = sortState
        } else {
            tableSortOverrides.removeValue(forKey: position)
        }
    }

    /// Returns the request state for canonical `key`, if part of the active plan.
    public func requestState(for key: DashboardRequestKey) -> DashboardRequestEntryState? {
        requestStates[key]
    }

    /// Returns the 24-hour event-rate sparkline state for issue `groupID`, if any.
    public func issueSparkline(for groupID: String) -> IssueSparklineState? {
        issueSparklines[groupID]
    }

    /// Returns whether `section` is currently expanded under the effective viewer/glance visibility.
    public func isSectionExpanded(_ section: DashboardSection) -> Bool {
        if let glanceVisibleSectionIDs {
            return glanceVisibleSectionIDs.contains(section.id)
        }
        return viewerState.isSectionExpanded(section)
    }

    internal var isExecutionActive: Bool {
        isVisible && isAppActive && !isLiveUpdatesPaused && !isReenrollmentBlocked && activeDocument != nil
    }

    internal func effectiveViewerState(for document: DashboardDocument) -> DashboardViewerState {
        guard let glanceVisibleSectionIDs else {
            return viewerState
        }
        var overrides = viewerState.sectionExpansionOverrides
        for section in document.sections {
            overrides[section.id] = glanceVisibleSectionIDs.contains(section.id)
        }
        return DashboardViewerState(
            rangeOverride: viewerState.rangeOverride,
            selectedVariables: viewerState.selectedVariables,
            sectionExpansionOverrides: overrides
        )
    }
}
