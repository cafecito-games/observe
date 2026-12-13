// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Closure type used by ``DashboardStore`` for periodic polling and SSE reconnect delays.
public typealias DashboardSleepClosure = @Sendable (Duration) async throws -> Void

/// Closure type returning a unit random value in `0...1` for deterministic reconnect jitter.
public typealias DashboardRandomUnitClosure = @Sendable () -> Double

/// Pure plan compilation closure injectable for deterministic runtime testing.
public typealias DashboardPlanCompiler =
    @Sendable (
        DashboardDocument,
        DashboardViewerState,
        DashboardMetricDiscovery,
        Date
    ) -> DashboardQueryPlan

/// Controls how ``DashboardStore`` derives its periodic refresh cadence from the active board.
///
/// Glance mode uses ``glanceDimmed(minimumInterval:multiplier:)`` to lower refresh cadence when
/// dimmed without creating a second polling loop.
public enum DashboardRefreshPolicy: Sendable, Hashable {
    /// Uses the document's configured refresh interval (defaulting to 30 seconds).
    case normal
    /// Slows periodic refresh while dimmed in Glance mode, enforcing a minimum cadence floor.
    case glanceDimmed(minimumInterval: TimeInterval = 120, multiplier: Double = 4)
    /// Overrides periodic refresh with an explicit positive interval in seconds.
    case fixed(TimeInterval)
    /// Disables periodic background polling while preserving explicit refreshes and replans.
    case manualOnly

    /// Resolves the effective periodic refresh interval in seconds, or `nil` for ``manualOnly``.
    public func effectiveInterval(documentInterval: TimeInterval?) -> TimeInterval? {
        let baseInterval: TimeInterval
        if let documentInterval, documentInterval.isFinite, documentInterval > 0 {
            baseInterval = documentInterval
        } else {
            baseInterval = DashboardStore.defaultRefreshInterval
        }

        switch self {
        case .normal:
            return baseInterval
        case .glanceDimmed(let minimumInterval, let multiplier):
            let effectiveMultiplier = (multiplier.isFinite && multiplier >= 1) ? multiplier : 1
            let scaled = baseInterval * effectiveMultiplier
            if minimumInterval.isFinite, minimumInterval > 0 {
                return max(minimumInterval, scaled)
            }
            return scaled
        case .fixed(let interval):
            if interval.isFinite, interval > 0 {
                return interval
            }
            return baseInterval
        case .manualOnly:
            return nil
        }
    }
}

/// Bounded newest-first state snapshot for one active `log_stream` subscription.
public struct DashboardLogStreamSnapshot: Sendable, Equatable {
    public let entries: [LogEntry]
    public let bufferLimit: Int
    public let didEvictRecords: Bool
    public let streamState: LogTailStreamState
    public let lastUpdatedAt: Date?

    /// Buffered log records in newest-first display order.
    public var records: [LogRecord] {
        entries.map(\.record)
    }

    public init(
        entries: [LogEntry] = [],
        bufferLimit: Int = CanonicalLogStreamRequest.defaultBufferLimit,
        didEvictRecords: Bool = false,
        streamState: LogTailStreamState = .idle,
        lastUpdatedAt: Date? = nil
    ) {
        self.entries = entries
        self.bufferLimit = max(1, bufferLimit)
        self.didEvictRecords = didEvictRecords
        self.streamState = streamState
        self.lastUpdatedAt = lastUpdatedAt
    }
}

/// Strongly-typed telemetry payload stored per canonical ``DashboardRequestKey``.
public enum DashboardRequestPayload: Sendable, Equatable {
    case metric(MetricQueryResult)
    case metricDistribution(MetricDistributionResult)
    case metricBatch(BatchMetricsResult)
    case log(LogPage)
    case logStream(DashboardLogStreamSnapshot)
    case issues([IssueGroup])
    case alerts(AlertsSnapshot)
    case transactions([TransactionRecord])
    case serviceGraph(ServiceGraph)
    case sessions([SessionRollup])

    public var metricResult: MetricQueryResult? {
        if case .metric(let result) = self {
            return result
        }
        return nil
    }

    public var metricDistributionResult: MetricDistributionResult? {
        if case .metricDistribution(let result) = self {
            return result
        }
        return nil
    }

    public var batchMetricsResult: BatchMetricsResult? {
        if case .metricBatch(let result) = self {
            return result
        }
        return nil
    }

    public var logPage: LogPage? {
        if case .log(let page) = self {
            return page
        }
        return nil
    }

    public var logStreamSnapshot: DashboardLogStreamSnapshot? {
        if case .logStream(let snapshot) = self {
            return snapshot
        }
        return nil
    }

    public var issueGroups: [IssueGroup]? {
        if case .issues(let groups) = self {
            return groups
        }
        return nil
    }

    public var alertsSnapshot: AlertsSnapshot? {
        if case .alerts(let snapshot) = self {
            return snapshot
        }
        return nil
    }

    public var transactionRecords: [TransactionRecord]? {
        if case .transactions(let records) = self {
            return records
        }
        return nil
    }

    public var serviceGraph: ServiceGraph? {
        if case .serviceGraph(let graph) = self {
            return graph
        }
        return nil
    }

    public var sessionRollups: [SessionRollup]? {
        if case .sessions(let rollups) = self {
            return rollups
        }
        return nil
    }
}

/// Execution and last-good state for one deduplicated ``DashboardRequestKey``.
public struct DashboardRequestEntryState: Sendable, Equatable {
    public let loadState: Loadable<DashboardRequestPayload>
    public let isRefreshing: Bool
    public let refreshError: ObserveError?
    public let lastSucceededAt: Date?

    public var payload: DashboardRequestPayload? {
        loadState.value
    }

    public var effectiveError: ObserveError? {
        refreshError ?? loadState.error
    }

    public init(
        loadState: Loadable<DashboardRequestPayload>,
        isRefreshing: Bool = false,
        refreshError: ObserveError? = nil,
        lastSucceededAt: Date? = nil
    ) {
        self.loadState = loadState
        self.isRefreshing = isRefreshing
        self.refreshError = refreshError
        self.lastSucceededAt = lastSucceededAt
    }
}

/// Evaluated formula payload projected from a ``BatchMetricsResult`` for one formula-backed widget.
public struct DashboardFormulaWidgetData: Sendable, Equatable {
    public let from: Date
    public let to: Date
    public let step: TimeInterval
    public let primary: BatchFormulaResult
    public let sparkline: BatchFormulaResult?
    public let comparisonBaseline: BatchFormulaResult?
    public let baseline: BatchFormulaResult?
    public let baselineFrom: Date?
    public let baselineTo: Date?

    /// Window span in seconds (`to - from`), matching `batchmetrics` rate reduction semantics.
    public var windowDuration: TimeInterval {
        to.timeIntervalSince(from)
    }

    public init(
        from: Date,
        to: Date,
        step: TimeInterval,
        primary: BatchFormulaResult,
        sparkline: BatchFormulaResult? = nil,
        comparisonBaseline: BatchFormulaResult? = nil,
        baseline: BatchFormulaResult? = nil,
        baselineFrom: Date? = nil,
        baselineTo: Date? = nil
    ) {
        self.from = from
        self.to = to
        self.step = step
        self.primary = primary
        self.sparkline = sparkline
        self.comparisonBaseline = comparisonBaseline
        self.baseline = baseline
        self.baselineFrom = baselineFrom
        self.baselineTo = baselineTo
    }
}

/// Projected runtime state for a single column inside a `table` widget.
public enum DashboardTableColumnPayload: Sendable, Equatable {
    case loading
    case metric(MetricQueryResult)
    case formula(DashboardFormulaWidgetData)
    case failed(ObserveError)
    case serverSupportRequired(DashboardServerSupportFeature)
}

/// Projected column execution paired with its runtime payload and refresh metadata.
public struct DashboardTableColumnData: Sendable, Equatable, Identifiable {
    public var id: String {
        column.id
    }

    public let column: DashboardTableColumnExecution
    public let payload: DashboardTableColumnPayload
    public let isRefreshing: Bool
    public let refreshError: ObserveError?
    public let lastSucceededAt: Date?

    public init(
        column: DashboardTableColumnExecution,
        payload: DashboardTableColumnPayload,
        isRefreshing: Bool = false,
        refreshError: ObserveError? = nil,
        lastSucceededAt: Date? = nil
    ) {
        self.column = column
        self.payload = payload
        self.isRefreshing = isRefreshing
        self.refreshError = refreshError
        self.lastSucceededAt = lastSucceededAt
    }
}

/// Strongly-typed projected data consumed by an executable dashboard widget renderer.
public enum DashboardWidgetData: Sendable, Equatable {
    case metric(primary: MetricQueryResult, previousWindow: MetricQueryResult?)
    case metricPair(x: MetricQueryResult, y: MetricQueryResult)
    case metricDistribution(MetricDistributionResult)
    case formula(DashboardFormulaWidgetData)
    case metricTable(plan: DashboardTableExecutionPlan, columns: [DashboardTableColumnData])
    case funnel(DashboardFunnelWidgetData)
    case log(primary: LogPage, previousWindow: LogPage?, bucketStep: TimeInterval?)
    case logStream(DashboardLogStreamSnapshot)
    case issues(issues: [IssueGroup], projection: DashboardIssueProjection)
    case alerts(snapshot: AlertsSnapshot, filteredStates: [AlertState], filter: DashboardAlertFilter)
    case transactions([TransactionRecord])
    case serviceGraph(ServiceGraph)
    case sessions([SessionRollup])
    case diagram(DashboardDiagramData)
}

/// Runtime loading, refresh, and last-good state for one executable dashboard widget.
public struct DashboardWidgetExecutionState: Sendable, Equatable {
    public let loadState: Loadable<DashboardWidgetData>
    public let isRefreshing: Bool
    public let refreshError: ObserveError?
    public let baselineError: ObserveError?
    public let primaryRequest: DashboardRequestKey
    public let previousWindowRequest: DashboardRequestKey?
    public let lastSucceededAt: Date?
    public let annotationResults: [DashboardAnnotationRuntimeResult]

    public var value: DashboardWidgetData? {
        loadState.value
    }

    public var error: ObserveError? {
        loadState.error
    }

    public var effectiveError: ObserveError? {
        refreshError ?? loadState.error
    }

    public var isLoaded: Bool {
        loadState.isLoaded
    }

    public var isLoading: Bool {
        loadState.isLoading
    }

    public var isFailed: Bool {
        loadState.isFailed
    }

    public init(
        loadState: Loadable<DashboardWidgetData>,
        isRefreshing: Bool = false,
        refreshError: ObserveError? = nil,
        baselineError: ObserveError? = nil,
        primaryRequest: DashboardRequestKey,
        previousWindowRequest: DashboardRequestKey? = nil,
        lastSucceededAt: Date? = nil,
        annotationResults: [DashboardAnnotationRuntimeResult] = []
    ) {
        self.loadState = loadState
        self.isRefreshing = isRefreshing
        self.refreshError = refreshError
        self.baselineError = baselineError
        self.primaryRequest = primaryRequest
        self.previousWindowRequest = previousWindowRequest
        self.lastSucceededAt = lastSucceededAt
        self.annotationResults = annotationResults
    }
}

/// Complete honest runtime state for a widget at a given ``DashboardWidgetPosition``.
public enum DashboardWidgetRuntimeState: Sendable, Equatable {
    /// Owning section is collapsed; zero requests issued or active.
    case collapsed
    /// Valid static widget requiring no telemetry request (for example, `note`).
    case staticWidget
    /// Explicit non-error placeholder for Stage 2 server features or unknown future widget types.
    case placeholder(DashboardPlaceholderReason)
    /// Fail-closed planning or runtime-cap error scoped to this widget.
    case planningFailed(DashboardPlanningError)
    /// Executable widget backed by one or more canonical requests.
    case executable(DashboardWidgetExecutionState)

    /// Returns the execution state when `.executable`, otherwise `nil`.
    public var executionState: DashboardWidgetExecutionState? {
        if case .executable(let state) = self {
            return state
        }
        return nil
    }

    /// Returns the widget's ``Loadable`` data when `.executable`, otherwise `nil`.
    public var loadState: Loadable<DashboardWidgetData>? {
        executionState?.loadState
    }
}
